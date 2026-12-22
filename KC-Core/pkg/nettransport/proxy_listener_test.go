package nettransport

import (
	"crypto/tls"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
)

const proxiedPerSource = 2

func loopbackProxy(t *testing.T) ProxyProtocol {
	t.Helper()
	_, loopback, err := net.ParseCIDR("127.0.0.0/8")
	require.NoError(t, err)
	return ProxyProtocol{TrustedProxies: []*net.IPNet{loopback}}
}

// forwarded opens a connection as the load balancer does: a PROXY header
// naming client, then whatever the client sends.
func forwarded(t *testing.T, addr, client string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, testDialTimeout)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	_, err = conn.Write([]byte("PROXY TCP4 " + client + " 127.0.0.1 40000 5000\r\n"))
	require.NoError(t, err)
	return conn
}

func stationTLS(pki *testPKI, conn net.Conn) *tls.Conn {
	return tls.Client(conn, &tls.Config{
		RootCAs:      pki.caPool,
		Certificates: []tls.Certificate{pki.clientCert},
		ServerName:   testServerName,
		MinVersion:   tls.VersionTLS12,
	})
}

// Behind the load balancer, a host flooding silent connections holds only its
// own share; a station from another client completes TLS and its handler sees
// the client the header named.
func TestListenerCountsForwardedConnectionsByTheirClient(t *testing.T) {
	clients := make(chan string, 2)
	limits := AdmissionLimits{MaxPending: testMaxPending, HandshakeTimeout: floodHandshakeTimeout, MaxPendingPerSource: proxiedPerSource, Proxy: loopbackProxy(t)}
	l, pki := startAdmissionListener(t, logger.NewNop(), limits, func(conn net.Conn, established func()) {
		established()
		clients <- conn.RemoteAddr().String()
		_, _ = conn.Read(make([]byte, 1))
		_ = conn.Close()
	})
	addr := l.Addr().String()

	for range floodSize {
		forwarded(t, addr, "198.51.100.7")
	}
	waitFor(t, func() bool { return l.pending.len() <= proxiedPerSource }, "the flooding client kept more than its share")

	station := stationTLS(pki, forwarded(t, addr, "203.0.113.9"))
	require.NoError(t, station.SetDeadline(time.Now().Add(testWaitTimeout)))
	require.NoError(t, station.Handshake(), "a forwarded station could not complete TLS through the flood")
	select {
	case client := <-clients:
		assert.Equal(t, "203.0.113.9:40000", client)
	case <-time.After(testWaitTimeout):
		t.Fatal("the forwarded station never reached its handler")
	}
}

// A trusted peer that opens with TLS instead of a header is refused, so a
// client reaching the listener on the balancer's network cannot pass as it.
func TestListenerRefusesATrustedPeerWithoutAHeader(t *testing.T) {
	limits := AdmissionLimits{MaxPending: testMaxPending, HandshakeTimeout: floodHandshakeTimeout, MaxPendingPerSource: proxiedPerSource, Proxy: loopbackProxy(t)}
	reached := make(chan struct{}, 1)
	l, pki := startAdmissionListener(t, logger.NewNop(), limits, func(conn net.Conn, established func()) {
		established()
		reached <- struct{}{}
		_ = conn.Close()
	})

	direct, err := dialStation(pki, l.Addr().String())
	if err == nil {
		t.Cleanup(func() { _ = direct.Close() })
	}
	require.Error(t, err, "a trusted peer without a header completed TLS")
	select {
	case <-reached:
		t.Fatal("a trusted peer without a header reached the handler")
	case <-time.After(floodHandshakeTimeout):
	}
	waitFor(t, func() bool { return l.pending.len() == 0 }, "the refused connection kept its slot")
}

// A malformed header from a trusted peer closes the connection.
func TestListenerClosesAMalformedHeader(t *testing.T) {
	limits := AdmissionLimits{MaxPending: testMaxPending, HandshakeTimeout: floodHandshakeTimeout, MaxPendingPerSource: proxiedPerSource, Proxy: loopbackProxy(t)}
	l, _ := startAdmissionListener(t, logger.NewNop(), limits, closeConn)
	conn, err := net.DialTimeout("tcp", l.Addr().String(), testDialTimeout)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	_, err = conn.Write([]byte("PROXY TCP4 not-an-ip 127.0.0.1 1 5000\r\n"))
	require.NoError(t, err)
	assert.True(t, closedByServer(conn))
	waitFor(t, func() bool { return l.pending.len() == 0 }, "the malformed header kept its slot")
}
