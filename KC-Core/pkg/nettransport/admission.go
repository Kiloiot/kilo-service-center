package nettransport

import (
	"container/list"
	"crypto/tls"
	"net"
	"sync"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/crypto"
)

// AdmissionLimits bound the connections a listener holds before their
// protocol connect completes.
type AdmissionLimits struct {
	// MaxPending is how many connections may be in their TLS handshake or
	// awaiting their protocol connect at once.
	MaxPending int
	// HandshakeTimeout bounds the TLS handshake of an accepted connection.
	HandshakeTimeout time.Duration
	// MaxPendingPerSource is how many of them one client address (an IPv6
	// /64) may hold; its newest connection displaces its own oldest.
	MaxPendingPerSource int
	// Proxy reads the client address a load balancer forwards; its zero value
	// trusts no peer.
	Proxy ProxyProtocol
}

func (a AdmissionLimits) valid() bool {
	return a.MaxPending > 0 && a.HandshakeTimeout > 0 && a.MaxPendingPerSource > 0
}

// unattributed groups the connections whose client is not known yet: those a
// trusted load balancer forwards until their PROXY header is read.
const unattributed = ""

// ipv6SourcePrefix is the prefix an IPv6 client is counted by: one site.
const ipv6SourcePrefix = 64

const bitsPerByte = 8

// sourceOf names the client address a connection is counted by.
func sourceOf(addr net.Addr) string {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok {
		return addr.String()
	}
	if v4 := tcp.IP.To4(); v4 != nil {
		return v4.String()
	}
	return tcp.IP.Mask(net.CIDRMask(ipv6SourcePrefix, net.IPv6len*bitsPerByte)).String()
}

// pendingConn is one connection in the admission table.
type pendingConn struct {
	raw net.Conn
	// connectingSince is when the TLS handshake completed; zero while it runs.
	connectingSince time.Time
	certificate     string
	source          string
	// admitted orders connections by arrival.
	admitted uint64
	byAge    *list.Element
	byCert   *list.Element
	bySource *list.Element
	gone     bool
}

// admissionTable holds the connections still before their protocol connect.
// A full table never refuses a newcomer; it closes the oldest connection of
// the client address holding the most slots, and a client over its own share
// closes its own oldest. One host opening connections without completing
// them therefore only displaces itself; displacing a legitimate peer takes
// more addresses than the table has slots.
//
// A connection that completes TLS with a client certificate closes the
// connections of the same certificate that have awaited their connect for
// longer than a whole handshake timeout: a live peer sends its connect at
// once (BSSCI and SCACI §3.3), so the peer gave them up and reconnected.
// Peers sharing one certificate that connect within that time keep their
// connections.
type admissionTable struct {
	mu         sync.Mutex
	max        int
	perSource  int
	admissions uint64
	staleAfter time.Duration
	now        func() time.Time
	byAge      *list.List
	byCert     map[string]*list.List
	bySource   map[string]*list.List
}

func newAdmissionTable(limits AdmissionLimits) *admissionTable {
	return &admissionTable{
		max:        limits.MaxPending,
		perSource:  limits.MaxPendingPerSource,
		staleAfter: limits.HandshakeTimeout,
		now:        time.Now,
		byAge:      list.New(),
		byCert:     make(map[string]*list.List),
		bySource:   make(map[string]*list.List),
	}
}

// admit enters raw, counted by source, and returns the connections whose
// slots it took. The caller closes the evicted connections.
func (t *admissionTable) admit(raw net.Conn, source string) (*pendingConn, []net.Conn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var evicted []net.Conn
	if t.byAge.Len() >= t.max {
		victim := t.largestSourceOldestLocked()
		t.removeLocked(victim)
		evicted = append(evicted, victim.raw)
	}
	t.admissions++
	p := &pendingConn{raw: raw, admitted: t.admissions}
	p.byAge = t.byAge.PushBack(p)
	return p, append(evicted, t.countLocked(p, source)...)
}

// attribute counts p, admitted unattributed, by the client its PROXY header
// named and returns the connections of that client it displaced; false when p
// was evicted meanwhile.
func (t *admissionTable) attribute(p *pendingConn, source string) (bool, []net.Conn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if p.gone {
		return false, nil
	}
	t.uncountLocked(p)
	return true, t.countLocked(p, source)
}

// countLocked files p under source and closes that source's oldest
// connections beyond its share. Unattributed connections share no quota.
func (t *admissionTable) countLocked(p *pendingConn, source string) []net.Conn {
	queue, ok := t.bySource[source]
	if !ok {
		queue = list.New()
		t.bySource[source] = queue
	}
	p.source = source
	p.bySource = queue.PushBack(p)
	if source == unattributed {
		return nil
	}
	var evicted []net.Conn
	for queue.Len() > t.perSource {
		oldest := queue.Front().Value.(*pendingConn)
		t.removeLocked(oldest)
		evicted = append(evicted, oldest.raw)
	}
	return evicted
}

// largestSourceOldestLocked picks the oldest connection of the source holding
// the most slots; among equal sources the one whose oldest is oldest.
func (t *admissionTable) largestSourceOldestLocked() *pendingConn {
	var victim *pendingConn
	most := 0
	for _, queue := range t.bySource {
		oldest := queue.Front().Value.(*pendingConn)
		if queue.Len() > most || (queue.Len() == most && oldest.admitted < victim.admitted) {
			most, victim = queue.Len(), oldest
		}
	}
	return victim
}

// advance moves p past its TLS handshake with the client certificate it
// presented and returns the stale connections of that certificate it
// replaces; false when p was evicted meanwhile. The caller closes the
// replaced connections.
func (t *admissionTable) advance(p *pendingConn, certificate string) (bool, []net.Conn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if p.gone {
		return false, nil
	}
	now := t.now()
	replaced := t.replaceStaleLocked(certificate, now.Add(-t.staleAfter))
	queue, ok := t.byCert[certificate]
	if !ok {
		queue = list.New()
		t.byCert[certificate] = queue
	}
	p.connectingSince = now
	p.certificate = certificate
	p.byCert = queue.PushBack(p)
	return true, replaced
}

// replaceStaleLocked removes the connections of certificate that have
// awaited their connect since before staleBefore.
func (t *admissionTable) replaceStaleLocked(certificate string, staleBefore time.Time) []net.Conn {
	var replaced []net.Conn
	for queue := t.byCert[certificate]; queue != nil && queue.Len() > 0; queue = t.byCert[certificate] {
		stale := queue.Front().Value.(*pendingConn)
		if !stale.connectingSince.Before(staleBefore) {
			break
		}
		t.removeLocked(stale)
		replaced = append(replaced, stale.raw)
	}
	return replaced
}

// release frees p's slot; releasing a connection again, or one that was
// evicted, changes nothing.
func (t *admissionTable) release(p *pendingConn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if p.gone {
		return
	}
	t.removeLocked(p)
}

// evicted reports whether p lost its slot to a newer connection.
func (t *admissionTable) evicted(p *pendingConn) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return p.gone
}

func (t *admissionTable) len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.byAge.Len()
}

func (t *admissionTable) uncountLocked(p *pendingConn) {
	if p.bySource == nil {
		return
	}
	queue := t.bySource[p.source]
	queue.Remove(p.bySource)
	if queue.Len() == 0 {
		delete(t.bySource, p.source)
	}
	p.bySource = nil
}

func (t *admissionTable) removeLocked(p *pendingConn) {
	t.byAge.Remove(p.byAge)
	t.uncountLocked(p)
	if p.byCert != nil {
		queue := t.byCert[p.certificate]
		queue.Remove(p.byCert)
		if queue.Len() == 0 {
			delete(t.byCert, p.certificate)
		}
	}
	p.gone = true
}

// clientCertificate names the verified leaf certificate of a completed
// handshake by its SHA-256 fingerprint, the form the base station registry
// stores; the listener's TLS configuration requires one.
func clientCertificate(state tls.ConnectionState) string {
	if len(state.PeerCertificates) == 0 {
		return ""
	}
	return crypto.CertFingerprintSHA256(state.PeerCertificates[0].Raw)
}
