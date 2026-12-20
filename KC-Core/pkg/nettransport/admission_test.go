package nettransport

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/crypto"
)

const (
	stationCertificate = "station-certificate"
	anotherCertificate = "another-certificate"
)

// peerConn is a connection that only names its peer, for the admission table.
type peerConn struct {
	net.Conn
	remote net.Addr
}

func (c peerConn) RemoteAddr() net.Addr { return c.remote }

func connFrom(ip string, port int) net.Conn {
	return peerConn{remote: &net.TCPAddr{IP: net.ParseIP(ip), Port: port}}
}

const tableHandshakeTimeout = time.Second

// testClock is a clock that moves only when a test moves it.
type testClock struct{ at time.Time }

func (c *testClock) now() time.Time { return c.at }

func (c *testClock) advance(d time.Duration) { c.at = c.at.Add(d) }

func newTestTable(maxPending int) *admissionTable {
	table, _ := newClockedTable(maxPending)
	return table
}

func newClockedTable(maxPending int) (*admissionTable, *testClock) {
	clock := &testClock{at: time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)}
	table := newAdmissionTable(AdmissionLimits{MaxPending: maxPending, HandshakeTimeout: tableHandshakeTimeout})
	table.now = clock.now
	return table, clock
}

// admitted admits a connection into a table with room.
func admitted(t *testing.T, table *admissionTable, raw net.Conn) *pendingConn {
	t.Helper()
	p, evicted := table.admit(raw)
	require.Nil(t, evicted)
	return p
}

// pastTLS moves p past its handshake with certificate and returns the
// connections it replaced.
func pastTLS(t *testing.T, table *admissionTable, p *pendingConn, certificate string) []net.Conn {
	t.Helper()
	advanced, replaced := table.advance(p, certificate)
	require.True(t, advanced)
	return replaced
}

func TestAdmissionTableAdmitsEveryNewcomerWhenFull(t *testing.T) {
	table := newTestTable(2)
	first := admitted(t, table, connFrom("203.0.113.1", 1))
	admitted(t, table, connFrom("203.0.113.2", 1))

	_, evicted := table.admit(connFrom("203.0.113.3", 1))
	assert.Equal(t, first.raw, evicted, "the oldest connection makes room for the newcomer")
	assert.Equal(t, 2, table.len())
	assert.True(t, table.evicted(first))
	advanced, _ := table.advance(first, stationCertificate)
	assert.False(t, advanced, "an evicted connection cannot go on to its connect")
}

// A connection past TLS gets no precedence over a younger handshake: the
// oldest goes, whatever its stage, so neither a handshake flood nor
// certificate holders idling after TLS can keep the youngest entries.
func TestAdmissionTableClosesTheOldestWhateverItsStage(t *testing.T) {
	table := newTestTable(3)
	idle := admitted(t, table, connFrom("198.51.100.7", 1))
	pastTLS(t, table, idle, anotherCertificate)
	handshake := admitted(t, table, connFrom("198.51.100.7", 2))
	station := admitted(t, table, connFrom("203.0.113.1", 1))

	_, evicted := table.admit(connFrom("198.51.100.7", 3))
	assert.Equal(t, idle.raw, evicted, "the oldest entry goes although it completed TLS")

	_, evicted = table.admit(connFrom("198.51.100.7", 4))
	assert.Equal(t, handshake.raw, evicted)
	assert.False(t, table.evicted(station), "the youngest entries stay")
}

// Age is when the connection was accepted: completing TLS does not make a
// connection younger.
func TestAdmissionTableAgeIsTheAcceptOrder(t *testing.T) {
	table := newTestTable(2)
	older := admitted(t, table, connFrom("203.0.113.1", 1))
	newer := admitted(t, table, connFrom("203.0.113.2", 1))
	pastTLS(t, table, newer, anotherCertificate)
	pastTLS(t, table, older, stationCertificate)

	_, evicted := table.admit(connFrom("203.0.113.3", 1))
	assert.Equal(t, older.raw, evicted)
	assert.False(t, table.evicted(newer))
}

func TestAdmissionTableLetsAReconnectingStationReplaceItsStaleAttempt(t *testing.T) {
	table, clock := newClockedTable(8)
	other := admitted(t, table, connFrom("203.0.113.9", 1))
	pastTLS(t, table, other, anotherCertificate)
	stale := admitted(t, table, connFrom("203.0.113.1", 1))
	pastTLS(t, table, stale, stationCertificate)
	clock.advance(tableHandshakeTimeout + time.Millisecond)
	reconnect := admitted(t, table, connFrom("203.0.113.1", 2))

	replaced := pastTLS(t, table, reconnect, stationCertificate)
	assert.Equal(t, []net.Conn{stale.raw}, replaced, "the attempt that outwaited a handshake timeout gives way")
	assert.True(t, table.evicted(stale))
	assert.False(t, table.evicted(other), "another certificate's pending connection stays")
	assert.Equal(t, 2, table.len())
}

// Stations sharing one certificate keep each other's connections while each
// is within a handshake timeout of its TLS handshake, whatever the order.
func TestAdmissionTableKeepsConnectingPeersOfASharedCertificate(t *testing.T) {
	table, clock := newClockedTable(8)
	first := admitted(t, table, connFrom("203.0.113.1", 1))
	assert.Empty(t, pastTLS(t, table, first, stationCertificate))
	clock.advance(tableHandshakeTimeout / 2)
	second := admitted(t, table, connFrom("203.0.113.2", 1))
	third := admitted(t, table, connFrom("203.0.113.3", 1))
	clock.advance(tableHandshakeTimeout / 2)

	assert.Empty(t, pastTLS(t, table, third, stationCertificate))
	assert.Empty(t, pastTLS(t, table, second, stationCertificate))
	assert.Equal(t, 3, table.len())
}

func TestAdmissionTableReplacesEveryStaleAttemptOfTheCertificate(t *testing.T) {
	table, clock := newClockedTable(8)
	first := admitted(t, table, connFrom("203.0.113.1", 1))
	second := admitted(t, table, connFrom("203.0.113.1", 2))
	pastTLS(t, table, first, stationCertificate)
	clock.advance(tableHandshakeTimeout / 2)
	pastTLS(t, table, second, stationCertificate)
	clock.advance(tableHandshakeTimeout + time.Millisecond)
	reconnect := admitted(t, table, connFrom("203.0.113.1", 3))

	replaced := pastTLS(t, table, reconnect, stationCertificate)
	assert.ElementsMatch(t, []net.Conn{first.raw, second.raw}, replaced)
	another := admitted(t, table, connFrom("203.0.113.1", 4))
	assert.Empty(t, pastTLS(t, table, another, stationCertificate), "a connection that just completed TLS stays")
	assert.Equal(t, 2, table.len())
}

func TestAdmissionTableReleaseIsIdempotent(t *testing.T) {
	table := newTestTable(2)
	p := admitted(t, table, connFrom("203.0.113.1", 1))
	q := admitted(t, table, connFrom("203.0.113.1", 2))
	pastTLS(t, table, q, stationCertificate)

	table.release(p)
	table.release(p)
	table.release(q)
	table.release(q)
	assert.Equal(t, 0, table.len(), "a release counted twice must not free a slot it does not hold")
	assert.Empty(t, table.byCert)
}

func TestClientCertificateIsTheLeafFingerprint(t *testing.T) {
	leaf := &x509.Certificate{Raw: []byte("leaf certificate")}
	intermediate := &x509.Certificate{Raw: []byte("intermediate certificate")}
	state := tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf, intermediate}}
	assert.Equal(t, crypto.CertFingerprintSHA256(leaf.Raw), clientCertificate(state))
}

func TestAdmissionLimitsValid(t *testing.T) {
	assert.True(t, AdmissionLimits{MaxPending: testMaxPending, HandshakeTimeout: time.Second}.valid())
	assert.False(t, AdmissionLimits{HandshakeTimeout: time.Second}.valid())
	assert.False(t, AdmissionLimits{MaxPending: testMaxPending}.valid())
}

func (t *admissionTable) len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.byAge.Len()
}
