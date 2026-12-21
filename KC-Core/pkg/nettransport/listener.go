// Package nettransport is the TLS listener and frame codec shared by the
// BSSCI and SCACI servers.
package nettransport

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
)

// ConnHandler serves one connection whose TLS handshake completed and returns
// when it is done; it calls established once the protocol connect completes,
// freeing the connection's admission slot.
type ConnHandler func(conn net.Conn, established func())

// ListenerConfig describes where and how a protocol server listens.
type ListenerConfig struct {
	// Name labels the listener in log lines.
	Name  string
	Addr  string
	Files TLSFiles
	TLS   TLSOptions
	// CertPollInterval is how often a deferred listener re-checks for the
	// certificate files.
	CertPollInterval time.Duration
	// OnListening runs once the socket is bound, immediately or after the
	// deferred certificate wait.
	OnListening func()
	// Admission bounds the connections still before their protocol connect.
	Admission AdmissionLimits
}

// admissionLogWindow is how often the listener reports the connections it
// closed to admit newer ones and the handshakes that failed.
const admissionLogWindow = time.Minute

// Listener binds a TCP socket, completes each connection's mutual-TLS
// handshake within the admission limits and hands it to its handler. When the
// certificate files are missing at Start it polls for them so a fresh
// deployment can generate certificates after boot.
type Listener struct {
	cfg           ListenerConfig
	log           logger.Logger
	handle        ConnHandler
	pending       *admissionTable
	evictions     *burstLog
	handshakeFail *burstLog

	mu      sync.Mutex
	ln      net.Listener
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	started bool
	stopped bool
}

// NewListener creates a listener; Start binds it.
func NewListener(cfg ListenerConfig, log logger.Logger, handle ConnHandler) *Listener {
	return &Listener{
		cfg:           cfg,
		log:           log,
		handle:        handle,
		pending:       newAdmissionTable(cfg.Admission),
		evictions:     newBurstLog(log, LogPendingConnectionsEvicted, cfg.Name, admissionLogWindow),
		handshakeFail: newBurstLog(log, LogTLSHandshakesFailed, cfg.Name, admissionLogWindow),
	}
}

// Start binds the socket, or starts polling for certificates when they are
// not on disk yet. ctx bounds the polling and the accept loop.
func (l *Listener) Start(ctx context.Context) error {
	if l.cfg.CertPollInterval <= 0 {
		return ErrInvalidCertPollInterval
	}
	if !l.cfg.Admission.valid() {
		return fmt.Errorf(errFmtInvalidAdmissionLimits, ErrInvalidAdmissionLimits,
			l.cfg.Admission.MaxPending, l.cfg.Admission.MaxPendingPerSource, l.cfg.Admission.HandshakeTimeout)
	}
	l.mu.Lock()
	switch {
	case l.stopped:
		l.mu.Unlock()
		return ErrListenerStopped
	case l.started:
		l.mu.Unlock()
		return ErrListenerAlreadyStarted
	}
	l.started = true
	l.ctx, l.cancel = context.WithCancel(ctx)
	l.mu.Unlock()

	if l.cfg.Files.Exist() {
		return l.listen()
	}
	l.log.WarnContext(l.ctx, LogCertsNotFound,
		logger.FieldComponent, l.cfg.Name,
		logger.FieldCert, l.cfg.Files.Cert,
		logger.FieldKey, l.cfg.Files.Key,
		logger.FieldCa, l.cfg.Files.CA)
	l.wg.Add(1)
	go l.pollCerts()
	return nil
}

// Listening reports whether the socket is bound and accepting.
func (l *Listener) Listening() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.ln != nil && !l.stopped
}

// Addr returns the bound address, or nil while the listener is deferred.
func (l *Listener) Addr() net.Addr {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ln == nil {
		return nil
	}
	return l.ln.Addr()
}

// Stop closes the socket and waits for the accept loop, the certificate poll
// and every connection handler. It is idempotent and safe before Start.
func (l *Listener) Stop() {
	l.mu.Lock()
	if l.stopped {
		l.mu.Unlock()
		return
	}
	l.stopped = true
	ln, cancel := l.ln, l.cancel
	l.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if ln != nil {
		if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			l.log.ErrorContext(l.ctx, LogCloseListenerFailed, logger.FieldComponent, l.cfg.Name, logger.FieldError, err)
		}
	}
	l.wg.Wait()
	l.evictions.finish(l.ctx)
	l.handshakeFail.finish(l.ctx)
}

func (l *Listener) listen() error {
	tlsConfig, err := BuildServerTLSConfig(l.cfg.Files, l.cfg.TLS)
	if err != nil {
		return fmt.Errorf(errFmtTLSConfig, err)
	}
	ln, err := net.Listen("tcp", l.cfg.Addr)
	if err != nil {
		return fmt.Errorf(errFmtListen, l.cfg.Addr, err)
	}

	l.mu.Lock()
	if l.stopped {
		l.mu.Unlock()
		if err := ln.Close(); err != nil {
			l.log.ErrorContext(l.ctx, LogCloseListenerFailed, logger.FieldComponent, l.cfg.Name, logger.FieldError, err)
		}
		return ErrListenerStopped
	}
	l.ln = ln
	l.mu.Unlock()

	l.log.InfoContext(l.ctx, LogListening, logger.FieldComponent, l.cfg.Name, logger.FieldAddress, ln.Addr().String())
	l.wg.Add(1)
	go l.accept(ln, tlsConfig)
	if l.cfg.OnListening != nil {
		l.cfg.OnListening()
	}
	return nil
}

func (l *Listener) pollCerts() {
	defer l.wg.Done()
	ticker := time.NewTicker(l.cfg.CertPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-l.ctx.Done():
			l.log.InfoContext(l.ctx, LogDeferredListenerCancelled, logger.FieldComponent, l.cfg.Name)
			return
		case <-ticker.C:
			if !l.cfg.Files.Exist() {
				continue
			}
			l.log.InfoContext(l.ctx, LogCertsDetected, logger.FieldComponent, l.cfg.Name)
			if err := l.listen(); err != nil {
				if errors.Is(err, ErrListenerStopped) {
					return
				}
				l.log.ErrorContext(l.ctx, LogDeferredListenerFailed, logger.FieldComponent, l.cfg.Name, logger.FieldError, err)
				continue
			}
			return
		}
	}
}

func (l *Listener) accept(ln net.Listener, tlsConfig *tls.Config) {
	defer l.wg.Done()
	for {
		raw, err := ln.Accept()
		if err != nil {
			if l.ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			l.log.ErrorContext(l.ctx, LogAcceptFailed, logger.FieldComponent, l.cfg.Name, logger.FieldError, err)
			continue
		}
		source := sourceOf(raw.RemoteAddr())
		if l.cfg.Admission.Proxy.trusts(raw.RemoteAddr()) {
			source = unattributed
		}
		pending, evicted := l.pending.admit(raw, source)
		for _, conn := range evicted {
			l.evict(conn)
		}
		l.wg.Add(1)
		go l.serve(pending, tlsConfig)
	}
}

// serve completes the TLS handshake of a pending connection within the
// handshake timeout and hands it to the handler; the slot is freed when the
// protocol connect completes or the connection ends.
func (l *Listener) serve(pending *pendingConn, tlsConfig *tls.Config) {
	defer l.wg.Done()
	defer l.pending.release(pending)
	deadline := time.Now().Add(l.cfg.Admission.HandshakeTimeout)
	client, ok := l.attribute(pending, deadline)
	if !ok {
		return
	}
	conn := tls.Server(client, tlsConfig)
	handshakeCtx, cancel := context.WithDeadline(l.ctx, deadline)
	err := conn.HandshakeContext(handshakeCtx)
	cancel()
	if err != nil {
		l.closeRaw(pending.raw)
		if !l.pending.evicted(pending) && l.ctx.Err() == nil {
			l.handshakeFail.note(l.ctx, client.RemoteAddr().String(), err)
		}
		return
	}
	advanced, replaced := l.pending.advance(pending, clientCertificate(conn.ConnectionState()))
	for _, stale := range replaced {
		l.evict(stale)
	}
	if !advanced {
		l.closeRaw(pending.raw)
		return
	}
	l.handle(conn, func() { l.pending.release(pending) })
}

// attribute reads the PROXY header a trusted load balancer opens the
// connection with and counts it by the client the header names.
func (l *Listener) attribute(pending *pendingConn, deadline time.Time) (net.Conn, bool) {
	if pending.source != unattributed {
		return pending.raw, true
	}
	client, addr, err := l.cfg.Admission.Proxy.acceptProxied(pending.raw, deadline)
	if err != nil {
		l.closeRaw(pending.raw)
		if !l.pending.evicted(pending) && l.ctx.Err() == nil {
			l.handshakeFail.note(l.ctx, pending.raw.RemoteAddr().String(), err)
		}
		return nil, false
	}
	attributed, displaced := l.pending.attribute(pending, sourceOf(addr))
	for _, conn := range displaced {
		l.evict(conn)
	}
	if !attributed {
		l.closeRaw(pending.raw)
		return nil, false
	}
	return client, true
}

// evict closes a connection whose admission slot a newer one took.
func (l *Listener) evict(raw net.Conn) {
	l.evictions.note(l.ctx, raw.RemoteAddr().String(), nil)
	l.closeRaw(raw)
}

// closeRaw closes the TCP connection under the TLS layer, so closing never
// waits on a close_notify to a peer that does not read.
func (l *Listener) closeRaw(raw net.Conn) {
	if err := raw.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		l.log.WarnContext(l.ctx, LogClosePendingConnectionFailed,
			logger.FieldComponent, l.cfg.Name, logger.FieldError, err)
	}
}
