package nettransport

import (
	"crypto/tls"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	bsscitest "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

const (
	floodSize             = 3 * testMaxPending
	floodHandshakeTimeout = time.Minute
	shortHandshakeTimeout = 100 * time.Millisecond
)

// silentPeer opens a TCP connection that never starts its TLS handshake.
func silentPeer(t *testing.T, addr string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, testDialTimeout)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// closedByServer reports whether the server closed conn without sending anything.
func closedByServer(conn net.Conn) bool {
	if err := conn.SetReadDeadline(time.Now().Add(testWaitTimeout)); err != nil {
		return false
	}
	_, err := conn.Read(make([]byte, 1))
	return err != nil && !isTimeout(err)
}

func isTimeout(err error) bool {
	netErr, ok := err.(net.Error)
	return ok && netErr.Timeout()
}

func startAdmissionListener(t *testing.T, log logger.Logger, limits AdmissionLimits, handle ConnHandler) (*Listener, *testPKI) {
	t.Helper()
	pki := newTestPKI(t)
	l := NewListener(ListenerConfig{
		Name:             testListenerName,
		Addr:             testLoopbackAddr,
		Files:            pki.files,
		TLS:              TLSOptions{MinVersion: "1.2"},
		CertPollInterval: testPollInterval,
		Admission:        limits,
	}, log, handle)
	require.NoError(t, l.Start(testutil.TestContext()))
	t.Cleanup(l.Stop)
	return l, pki
}

func dialStation(pki *testPKI, addr string) (*tls.Conn, error) {
	return tls.DialWithDialer(&net.Dialer{Timeout: testDialTimeout}, "tcp", addr, &tls.Config{
		RootCAs:      pki.caPool,
		Certificates: []tls.Certificate{pki.clientCert},
		ServerName:   testServerName,
		MinVersion:   tls.VersionTLS12,
	})
}

func entriesWith(log *bsscitest.RecordingLogger, message string) []bsscitest.RecordedEntry {
	return log.FilterMessage(message)
}

// From one address, as behind a load balancer that rewrites every source,
// three times the table's worth of silent connections cannot keep a station
// with a certificate from completing TLS and reaching its handler.
func TestListenerAdmitsAStationThroughAFloodOfSilentConnections(t *testing.T) {
	reached := make(chan struct{}, 1)
	l, pki := startAdmissionListener(t, logger.NewNop(),
		admissionWithHandshakeTimeout(floodHandshakeTimeout),
		func(conn net.Conn, established func()) {
			established()
			reached <- struct{}{}
			_, _ = conn.Read(make([]byte, 1))
			_ = conn.Close()
		})
	addr := l.Addr().String()

	flood := make([]net.Conn, 0, floodSize)
	for range floodSize {
		flood = append(flood, silentPeer(t, addr))
	}
	waitFor(t, func() bool { return l.pending.len() == testMaxPending }, "the flood did not fill the table")

	station, err := dialStation(pki, addr)
	require.NoError(t, err, "a station could not complete TLS through the flood")
	t.Cleanup(func() { _ = station.Close() })
	select {
	case <-reached:
	case <-time.After(testWaitTimeout):
		t.Fatal("the station never reached its handler")
	}
	assert.LessOrEqual(t, l.pending.len(), testMaxPending)
	assert.True(t, closedByServer(flood[0]), "the oldest silent connection kept its slot")
}

// A peer that never starts TLS is closed after the handshake timeout, and its
// slot is free again.
func TestListenerClosesASilentPeerAfterTheHandshakeTimeout(t *testing.T) {
	l, _ := startAdmissionListener(t, logger.NewNop(),
		admissionWithHandshakeTimeout(shortHandshakeTimeout), closeConn)

	silent := silentPeer(t, l.Addr().String())
	assert.True(t, closedByServer(silent))
	waitFor(t, func() bool { return l.pending.len() == 0 }, "a timed-out handshake kept its slot")
}

// Every way a connection leaves, completed connect, a handler that returns
// without one, a peer that hangs up, eviction or a timeout, frees its slot.
func TestListenerSlotsNeverLeak(t *testing.T) {
	hold := make(chan struct{})
	handlerDone := make(chan struct{}, 2*testMaxPending)
	awaitHandlers := func(n int) {
		t.Helper()
		for range n {
			select {
			case <-handlerDone:
			case <-time.After(testWaitTimeout):
				t.Fatal("a handler did not return")
			}
		}
	}
	l, pki := startAdmissionListener(t, logger.NewNop(),
		admissionWithHandshakeTimeout(shortHandshakeTimeout),
		func(conn net.Conn, established func()) {
			defer func() { handlerDone <- struct{}{} }()
			defer func() { _ = conn.Close() }()
			buf := make([]byte, 1)
			if _, err := conn.Read(buf); err == nil && buf[0] == testHandlerHelloByte {
				established()
				<-hold
			}
		})
	addr := l.Addr().String()

	for range 2 {
		station, err := dialStation(pki, addr)
		require.NoError(t, err)
		_, err = station.Write([]byte{testHandlerHelloByte})
		require.NoError(t, err)
		t.Cleanup(func() { _ = station.Close() })
	}
	quitter, err := dialStation(pki, addr)
	require.NoError(t, err)
	require.NoError(t, quitter.Close())
	awaitHandlers(1)
	for range floodSize {
		silentPeer(t, addr)
	}

	waitFor(t, func() bool { return l.pending.len() == 0 }, "slots stayed taken after every connection left the table")
	close(hold)
	awaitHandlers(2)
	assert.Equal(t, 0, l.pending.len())
}

// A flood is reported as one line when it starts and one line with the count
// of the rest, not one line per connection.
func TestListenerReportsEvictionsAndFailedHandshakesOncePerWindow(t *testing.T) {
	log := bsscitest.NewRecordingLogger()
	l, _ := startAdmissionListener(t, log,
		admissionWithHandshakeTimeout(shortHandshakeTimeout), closeConn)
	addr := l.Addr().String()

	silent := make([]net.Conn, 0, floodSize)
	for range floodSize {
		silent = append(silent, silentPeer(t, addr))
	}
	for _, conn := range silent {
		require.True(t, closedByServer(conn))
	}
	waitFor(t, func() bool { return l.pending.len() == 0 }, "the flood kept slots")
	l.Stop()

	evictions := entriesWith(log, LogPendingConnectionsEvicted)
	failures := entriesWith(log, LogTLSHandshakesFailed)
	for _, entries := range [][]bsscitest.RecordedEntry{evictions, failures} {
		require.NotEmpty(t, entries)
		assert.LessOrEqual(t, len(entries), 2, "one line at once and at most one summary per window")
		assert.Equal(t, 1, entries[0].FieldMap()[logger.FieldCount])
	}

	total := func(entries []bsscitest.RecordedEntry) int {
		sum := 0
		for _, entry := range entries {
			sum += entry.FieldMap()[logger.FieldCount].(int)
		}
		return sum
	}
	assert.Equal(t, floodSize, total(evictions)+total(failures), "every silent connection is counted exactly once")
}

func admissionWithHandshakeTimeout(timeout time.Duration) AdmissionLimits {
	return AdmissionLimits{MaxPending: testMaxPending, HandshakeTimeout: timeout, MaxPendingPerSource: testMaxPending}
}
