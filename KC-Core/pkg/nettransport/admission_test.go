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

const (
	limitsPending       = 4
	limitsPerSource     = 2
	floodTablePending   = 8
	floodTablePerSource = 3
	stationPort         = 1
	noPending           = 0
	firstFloodPort      = 1
	floodPorts          = 100
)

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
	table := newAdmissionTable(AdmissionLimits{MaxPending: maxPending, HandshakeTimeout: tableHandshakeTimeout, MaxPendingPerSource: maxPending})
	table.now = clock.now
	return table, clock
}

// admitted admits a connection into a table with room.
func admitted(t *testing.T, table *admissionTable, raw net.Conn) *pendingConn {
	t.Helper()
	p, evicted := admitFrom(table, raw)
	require.Empty(t, evicted)
	return p
}

// admitFrom admits raw counted by its own address.
func admitFrom(table *admissionTable, raw net.Conn) (*pendingConn, []net.Conn) {
	return table.admit(raw, sourceOf(raw.RemoteAddr()))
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
	first := admitted(t, table, connFrom("203.0.113.1", stationPort))
	admitted(t, table, connFrom("203.0.113.2", 1))

	_, evicted := admitFrom(table, connFrom("203.0.113.3", 1))
	assert.Equal(t, []net.Conn{first.raw}, evicted, "the oldest connection makes room for the newcomer")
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
	station := admitted(t, table, connFrom("203.0.113.1", stationPort))

	_, evicted := admitFrom(table, connFrom("198.51.100.7", 3))
	assert.Equal(t, []net.Conn{idle.raw}, evicted, "the oldest entry goes although it completed TLS")

	_, evicted = admitFrom(table, connFrom("198.51.100.7", 4))
	assert.Equal(t, []net.Conn{handshake.raw}, evicted)
	assert.False(t, table.evicted(station), "the youngest entries stay")
}

// Age is when the connection was accepted: completing TLS does not make a
// connection younger.
func TestAdmissionTableAgeIsTheAcceptOrder(t *testing.T) {
	table := newTestTable(2)
	older := admitted(t, table, connFrom("203.0.113.1", stationPort))
	newer := admitted(t, table, connFrom("203.0.113.2", 1))
	pastTLS(t, table, newer, anotherCertificate)
	pastTLS(t, table, older, stationCertificate)

	_, evicted := admitFrom(table, connFrom("203.0.113.3", 1))
	assert.Equal(t, []net.Conn{older.raw}, evicted)
	assert.False(t, table.evicted(newer))
}

func TestAdmissionTableLetsAReconnectingStationReplaceItsStaleAttempt(t *testing.T) {
	table, clock := newClockedTable(8)
	other := admitted(t, table, connFrom("203.0.113.9", 1))
	pastTLS(t, table, other, anotherCertificate)
	stale := admitted(t, table, connFrom("203.0.113.1", stationPort))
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
	first := admitted(t, table, connFrom("203.0.113.1", stationPort))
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
	first := admitted(t, table, connFrom("203.0.113.1", stationPort))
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
	p := admitted(t, table, connFrom("203.0.113.1", stationPort))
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
	assert.True(t, AdmissionLimits{MaxPending: limitsPending, HandshakeTimeout: time.Second, MaxPendingPerSource: limitsPerSource}.valid())
	assert.False(t, AdmissionLimits{MaxPending: limitsPending, HandshakeTimeout: time.Second}.valid(), "a per-source share is required")
	assert.False(t, AdmissionLimits{MaxPending: noPending, HandshakeTimeout: time.Second, MaxPendingPerSource: limitsPerSource}.valid())
	assert.False(t, AdmissionLimits{MaxPending: limitsPending, MaxPendingPerSource: limitsPerSource}.valid())
}

func newSharedTable(maxPending, perSource int) *admissionTable {
	return newAdmissionTable(AdmissionLimits{MaxPending: maxPending, HandshakeTimeout: tableHandshakeTimeout, MaxPendingPerSource: perSource})
}

// One host opening connections it never completes only displaces its own.
func TestAdmissionTableAFloodingHostDisplacesOnlyItself(t *testing.T) {
	table := newSharedTable(floodTablePending, floodTablePerSource)
	station := admitted(t, table, connFrom("203.0.113.1", stationPort))
	var flood []*pendingConn
	for port := firstFloodPort; port <= floodPorts; port++ {
		p, evicted := admitFrom(table, connFrom("198.51.100.7", port))
		flood = append(flood, p)
		for _, conn := range evicted {
			assert.NotEqual(t, station.raw, conn, "the station is never displaced by the flooding host")
		}
	}
	assert.False(t, table.evicted(station))
	assert.Equal(t, 4, table.len(), "the flooding host holds only its share")
	assert.False(t, table.evicted(flood[len(flood)-1]), "its newest connection stays")
}

// A full table takes the slot from the address holding the most.
func TestAdmissionTableFullClosesTheLargestSourcesOldest(t *testing.T) {
	table := newSharedTable(4, 4)
	station := admitted(t, table, connFrom("203.0.113.1", stationPort))
	busyOldest := admitted(t, table, connFrom("198.51.100.7", 1))
	admitted(t, table, connFrom("198.51.100.7", 2))
	admitted(t, table, connFrom("192.0.2.5", 1))

	_, evicted := admitFrom(table, connFrom("192.0.2.9", 1))
	assert.Equal(t, []net.Conn{busyOldest.raw}, evicted)
	assert.False(t, table.evicted(station), "the older single connection of another address stays")
}

// A connection forwarded by the load balancer is counted by the client its
// PROXY header names, and only then shares that client's quota.
func TestAdmissionTableAttributesAForwardedConnection(t *testing.T) {
	table := newSharedTable(8, 1)
	first, evicted := table.admit(connFrom("10.128.173.223", 1), unattributed)
	require.Empty(t, evicted)
	second, evicted := table.admit(connFrom("10.128.173.223", 2), unattributed)
	require.Empty(t, evicted, "unattributed connections share no per-source quota")

	ok, displaced := table.attribute(first, "203.0.113.7")
	require.True(t, ok)
	assert.Empty(t, displaced)
	ok, displaced = table.attribute(second, "203.0.113.7")
	require.True(t, ok)
	assert.Equal(t, []net.Conn{first.raw}, displaced, "the client over its share loses its own oldest")

	table.release(second)
	ok, _ = table.attribute(second, "203.0.113.8")
	assert.False(t, ok, "a released connection is not attributed")
}

func (t *admissionTable) len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.byAge.Len()
}
