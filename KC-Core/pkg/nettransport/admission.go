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
}

func (a AdmissionLimits) valid() bool {
	return a.MaxPending > 0 && a.HandshakeTimeout > 0
}

// pendingConn is one connection in the admission table.
type pendingConn struct {
	raw net.Conn
	// connectingSince is when the TLS handshake completed; zero while it runs.
	connectingSince time.Time
	certificate     string
	byAge           *list.Element
	byCert          *list.Element
	gone            bool
}

// admissionTable holds the connections still before their protocol connect.
// A full table never refuses a newcomer; it closes the connection accepted
// longest ago, whether it is still in its TLS handshake or already awaiting
// its connect. A legitimate peer completes both in well under a second, so
// it is always among the youngest entries: displacing it takes more new
// connections than the table holds within that time.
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
	staleAfter time.Duration
	now        func() time.Time
	byAge      *list.List
	byCert     map[string]*list.List
}

func newAdmissionTable(limits AdmissionLimits) *admissionTable {
	return &admissionTable{
		max:        limits.MaxPending,
		staleAfter: limits.HandshakeTimeout,
		now:        time.Now,
		byAge:      list.New(),
		byCert:     make(map[string]*list.List),
	}
}

// admit enters raw at its TLS handshake and returns the connection whose
// slot it took, nil when the table had room. The caller closes the evicted
// connection.
func (t *admissionTable) admit(raw net.Conn) (*pendingConn, net.Conn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var evicted net.Conn
	if t.byAge.Len() >= t.max {
		oldest := t.byAge.Front().Value.(*pendingConn)
		t.removeLocked(oldest)
		evicted = oldest.raw
	}
	p := &pendingConn{raw: raw}
	p.byAge = t.byAge.PushBack(p)
	return p, evicted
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

func (t *admissionTable) removeLocked(p *pendingConn) {
	t.byAge.Remove(p.byAge)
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
