package nettransport

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

const (
	// productionPending and the timeouts below are the shipped defaults.
	productionPending          = 512
	productionHandshakeTimeout = 10 * time.Second
	productionConnectWindow    = 30 * time.Second
	// slowHandshakeWriteDelay makes a station's TLS handshake take about
	// 400 ms: two client flights, each delayed this long.
	slowHandshakeWriteDelay = 200 * time.Millisecond
	// stationConnectDelay stands in for the round trip and lookups between
	// TLS and conCmp.
	stationConnectDelay   = 100 * time.Millisecond
	stationHandshakeTime  = 2*slowHandshakeWriteDelay + stationConnectDelay
	stationDeadline       = 10 * time.Second
	stationReconnectPause = 100 * time.Millisecond
	// staleAttemptAge is the handshake timeout of the reconnect test: past it
	// a pending connection of the reconnecting station counts as given up.
	staleAttemptAge      = 500 * time.Millisecond
	stationReachTimeout  = 2 * time.Second
	legitStations        = 20
	sharedStations       = 30
	attackerCertificates = productionPending
	// attackerOpensPerSecond is what the attackers open together, reopening
	// each connection as soon as it closes: more than half the rate that
	// displaces a station (productionPending per stationHandshakeTime).
	attackerOpensPerSecond = 600
	stalledFloodPerSecond  = 300
)

// slowConn delays every write, as a base station on a slow link does during
// its handshake.
type slowConn struct {
	net.Conn
	delay time.Duration
}

func (c slowConn) Write(b []byte) (int, error) {
	time.Sleep(c.delay)
	return c.Conn.Write(b)
}

// markerHandler reports, per marker byte, the connections that sent their
// marker in time (their connect) and closes the others at the connect window.
type markerHandler struct {
	window  time.Duration
	mu      sync.Mutex
	reached map[byte]chan struct{}
}

func newMarkerHandler(window time.Duration, markers ...byte) *markerHandler {
	h := &markerHandler{window: window, reached: make(map[byte]chan struct{})}
	for _, m := range markers {
		h.reached[m] = make(chan struct{}, 1)
	}
	return h
}

func (h *markerHandler) serve(conn net.Conn, established func()) {
	defer func() { _ = conn.Close() }()
	buf := make([]byte, 1)
	if err := conn.SetReadDeadline(time.Now().Add(h.window)); err != nil {
		return
	}
	if _, err := conn.Read(buf); err != nil {
		return
	}
	h.mu.Lock()
	reached, ok := h.reached[buf[0]]
	h.mu.Unlock()
	if !ok {
		return
	}
	established()
	reached <- struct{}{}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		return
	}
	_, _ = conn.Read(buf)
}

func (h *markerHandler) waitReached(marker byte, timeout time.Duration) bool {
	select {
	case <-h.reached[marker]:
		return true
	case <-time.After(timeout):
		return false
	}
}

// closedWithin reports whether the server closed conn before the timeout.
func closedWithin(conn net.Conn, timeout time.Duration) bool {
	if err := conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return false
	}
	_, err := conn.Read(make([]byte, 1))
	return err != nil && !isTimeout(err)
}

func clientTLS(pki *testPKI, cert tls.Certificate) *tls.Config {
	return &tls.Config{
		RootCAs:      pki.caPool,
		Certificates: []tls.Certificate{cert},
		ServerName:   testServerName,
		MinVersion:   tls.VersionTLS12,
	}
}

func productionAdmission() AdmissionLimits {
	return AdmissionLimits{MaxPending: productionPending, HandshakeTimeout: productionHandshakeTimeout, MaxPendingPerSource: productionPending}
}

// dialSlowStation completes a TLS handshake slowed to about 400 ms.
func dialSlowStation(addr string, cfg *tls.Config) (*tls.Conn, error) {
	raw, err := net.DialTimeout("tcp", addr, testDialTimeout)
	if err != nil {
		return nil, err
	}
	conn := tls.Client(slowConn{Conn: raw, delay: slowHandshakeWriteDelay}, cfg)
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testDialTimeout)
	defer cancel()
	if err := conn.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return nil, err
	}
	return conn, nil
}

// stationGetsThrough reconnects, as a base station does after a lost
// connection, until a connection completes TLS and its handler receives the
// station's connect, or the deadline passes.
func stationGetsThrough(addr string, cfg *tls.Config, marker byte, handler *markerHandler) bool {
	deadline := time.Now().Add(stationDeadline)
	for ; time.Now().Before(deadline); time.Sleep(stationReconnectPause) {
		conn, err := dialSlowStation(addr, cfg)
		if err != nil {
			continue
		}
		time.Sleep(stationConnectDelay)
		if _, err := conn.Write([]byte{marker}); err != nil {
			_ = conn.Close()
			continue
		}
		if handler.waitReached(marker, stationReachTimeout) {
			_ = conn.Close()
			return true
		}
		_ = conn.Close()
	}
	return false
}

// stationsGetThrough runs one station per marker at once and counts those
// that reached their connect.
func stationsGetThrough(addr string, configs []*tls.Config, markers []byte, handler *markerHandler) int {
	var wg sync.WaitGroup
	var through atomic.Int64
	for i, marker := range markers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if stationGetsThrough(addr, configs[i], marker, handler) {
				through.Add(1)
			}
		}()
	}
	wg.Wait()
	return int(through.Load())
}

func markerRange(n int) []byte {
	markers := make([]byte, n)
	for i := range markers {
		markers[i] = byte(i + 1)
	}
	return markers
}

// idleHolders keeps one mutual-TLS connection per certificate open without
// ever sending a connect, and reopens each one as soon as it closes, all of
// them together at most perSecond times a second.
type idleHolders struct {
	cancel context.CancelFunc
	wg     sync.WaitGroup
	opened atomic.Int64
}

func startIdleHolders(addr string, configs []*tls.Config, perSecond int) *idleHolders {
	ctx, cancel := context.WithCancel(testutil.TestContext())
	h := &idleHolders{cancel: cancel}
	tokens := make(chan struct{})
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		ticker := time.NewTicker(time.Second / time.Duration(perSecond))
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				select {
				case tokens <- struct{}{}:
				case <-ctx.Done():
					return
				default:
				}
			}
		}
	}()
	for _, cfg := range configs {
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			dialer := &tls.Dialer{NetDialer: &net.Dialer{Timeout: testDialTimeout}, Config: cfg}
			for ctx.Err() == nil {
				h.opened.Add(1)
				if conn, err := dialer.DialContext(ctx, "tcp", addr); err == nil {
					stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
					_, _ = conn.Read(make([]byte, 1))
					stop()
					_ = conn.Close()
				}
				select {
				case <-ctx.Done():
				case <-tokens:
				}
			}
		}()
	}
	return h
}

func (h *idleHolders) stop() {
	h.cancel()
	h.wg.Wait()
}

// stalledFlood opens plain TCP connections at a fixed rate that never start
// their TLS handshake.
type stalledFlood struct {
	cancel context.CancelFunc
	wg     sync.WaitGroup
	mu     sync.Mutex
	conns  []net.Conn
}

func startStalledFlood(addr string, perSecond int) *stalledFlood {
	ctx, cancel := context.WithCancel(testutil.TestContext())
	f := &stalledFlood{cancel: cancel}
	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		ticker := time.NewTicker(time.Second / time.Duration(perSecond))
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				conn, err := net.DialTimeout("tcp", addr, testDialTimeout)
				if err != nil {
					continue
				}
				f.mu.Lock()
				f.conns = append(f.conns, conn)
				f.mu.Unlock()
			}
		}
	}()
	return f
}

func (f *stalledFlood) stop() {
	f.cancel()
	f.wg.Wait()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, conn := range f.conns {
		_ = conn.Close()
	}
}

// Holders of a table's worth of distinct valid certificates keep idle
// mutual-TLS connections open and reopen them as they close; stations with
// certificates of their own and 400 ms handshakes still reach their connect,
// because the attackers' oldest connections give way first.
func TestListenerAdmitsStationsWhileATableOfCertificatesHoldsIdleConnections(t *testing.T) {
	markers := markerRange(legitStations)
	handler := newMarkerHandler(productionConnectWindow, markers...)
	l, pki := startAdmissionListener(t, logger.NewNop(), productionAdmission(), handler.serve)
	addr := l.Addr().String()

	attackers := make([]*tls.Config, attackerCertificates)
	for i := range attackers {
		attackers[i] = clientTLS(pki, pki.issueClient(testClientCN))
	}
	stations := make([]*tls.Config, legitStations)
	for i := range stations {
		stations[i] = clientTLS(pki, pki.issueClient(testClientCN))
	}
	holders := startIdleHolders(addr, attackers, attackerOpensPerSecond)
	waitFor(t, func() bool { return pastTLSCount(l.pending) == productionPending }, "the attackers did not fill the table past TLS")

	attackStart, openedBefore := time.Now(), holders.opened.Load()
	through := stationsGetThrough(addr, stations, markers, handler)
	attackRate := float64(holders.opened.Load()-openedBefore) / time.Since(attackStart).Seconds()
	holders.stop()

	assert.Equal(t, legitStations, through, "stations kept out by idle certificate holders")
	assert.Less(t, attackRate, float64(productionPending)/stationHandshakeTime.Seconds(),
		"the attackers must stay below the documented displacement rate")
	t.Logf("attackers opened %.0f connections/s", attackRate)
	waitFor(t, func() bool { return l.pending.len() == 0 }, "slots stayed taken after the attackers stopped")
}

// Stations that share one certificate reconnect together while a flood of
// connections that never start TLS keeps the table full.
func TestListenerAdmitsStationsSharingACertificateThroughAStalledHandshakeFlood(t *testing.T) {
	markers := markerRange(sharedStations)
	handler := newMarkerHandler(productionConnectWindow, markers...)
	l, pki := startAdmissionListener(t, logger.NewNop(), productionAdmission(), handler.serve)
	addr := l.Addr().String()

	flood := startStalledFlood(addr, stalledFloodPerSecond)
	t.Cleanup(flood.stop)
	waitFor(t, func() bool { return l.pending.len() == productionPending }, "the flood did not fill the table")

	shared := clientTLS(pki, pki.clientCert)
	configs := make([]*tls.Config, sharedStations)
	for i := range configs {
		configs[i] = shared
	}
	through := stationsGetThrough(addr, configs, markers, handler)
	flood.stop()

	assert.Equal(t, sharedStations, through, "stations sharing a certificate lost to connections that never started TLS")
	waitFor(t, func() bool { return l.pending.len() == 0 }, "slots stayed taken after the flood stopped")
}

// A station that reconnects while its previous attempt still waits for its
// connect gets the new connection; the stale one is closed at once and the
// pending connection of another station stays.
func TestListenerClosesAStationsStalePendingConnectionForItsReconnect(t *testing.T) {
	const stationMarker = 7
	handler := newMarkerHandler(testWaitTimeout, stationMarker)
	l, pki := startAdmissionListener(t, logger.NewNop(), admissionWithHandshakeTimeout(staleAttemptAge), handler.serve)
	addr := l.Addr().String()
	otherCert := pki.issueClient(testClientCN)

	other, err := tls.Dial("tcp", addr, clientTLS(pki, otherCert))
	require.NoError(t, err)
	t.Cleanup(func() { _ = other.Close() })
	stale, err := tls.Dial("tcp", addr, clientTLS(pki, pki.clientCert))
	require.NoError(t, err)
	t.Cleanup(func() { _ = stale.Close() })
	waitFor(t, func() bool { return pastTLSCount(l.pending) == 2 }, "the stations are not pending")
	time.Sleep(staleAttemptAge + stationReconnectPause)

	reconnect, err := tls.Dial("tcp", addr, clientTLS(pki, pki.clientCert))
	require.NoError(t, err)
	t.Cleanup(func() { _ = reconnect.Close() })

	assert.True(t, closedWithin(stale, testWaitTimeout), "the station's stale attempt kept its slot")
	_, err = reconnect.Write([]byte{stationMarker})
	require.NoError(t, err)
	assert.True(t, handler.waitReached(stationMarker, stationReachTimeout), "the reconnect did not reach its connect")
	require.NoError(t, other.SetReadDeadline(time.Now().Add(stationReachTimeout/4)))
	_, err = other.Read(make([]byte, 1))
	var netErr net.Error
	assert.True(t, errors.As(err, &netErr) && netErr.Timeout(), "another station's pending connection gave way instead: %v", err)
	assert.Equal(t, 1, l.pending.len(), "only the other station is still pending")
}

// pastTLSCount is how many pending connections completed their handshake.
func pastTLSCount(table *admissionTable) int {
	table.mu.Lock()
	defer table.mu.Unlock()
	var count int
	for _, queue := range table.byCert {
		count += queue.Len()
	}
	return count
}
