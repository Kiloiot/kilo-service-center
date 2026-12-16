package bssci

import (
	"sync"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// coalescedWrite keeps at most one writer per session for a value every
// frame marks dirty; the writer reads the newest value each round until none
// is pending.
type coalescedWrite struct {
	mu      sync.Mutex
	dirty   bool
	running bool
}

// request marks the value dirty and reports whether the caller must start
// the writer because none is running.
func (f *coalescedWrite) request() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dirty = true
	if f.running {
		return false
	}
	f.running = true
	return true
}

// next takes the dirty mark and reports whether a write is due; when none is,
// the writer stops.
func (f *coalescedWrite) next() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.dirty {
		f.running = false
		return false
	}
	f.dirty = false
	return true
}

// coalesce runs write after a frame dirtied its value, keeping one write in
// flight per value instead of one per frame.
func (s *Server) coalesce(w *coalescedWrite, write func()) {
	if !w.request() {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for w.next() {
			write()
		}
	}()
}

// persistSessionCounters persists the session's operation counters after a
// frame advanced them.
func (s *Server) persistSessionCounters(session *Session) {
	s.coalesce(&session.counterFlush, func() { s.updateSessionCounters(session) })
}

// persistLastSeen records that an established session's base station was heard.
func (s *Server) persistLastSeen(session *Session) {
	s.coalesce(&session.lastSeenFlush, func() { s.updateLastSeen(session) })
}

func (s *Server) updateLastSeen(session *Session) {
	ctx := s.sessionContext(session)
	if err := s.connectionRegistry.UpdateLastSeen(ctx, mioty.EUI64(session.BaseStationEUI).ToBytes()); err != nil {
		s.logger.DebugContext(ctx, LogBSSCIFailedToUpdateLastSeen,
			logger.FieldEui, session.BaseStationEUI,
			logger.FieldError, err)
	}
}

// updateSessionCounters writes the session's operation counters; the frame
// path keeps its debug-only error handling, the teardown persists the final
// counters itself.
func (s *Server) updateSessionCounters(session *Session) {
	if err := s.sessionSvc.UpdateSessionCounters(s.safeCtx(), session); err != nil {
		lastBsOpID, lastScOpID := session.OperationCounters()
		s.logger.DebugContext(s.safeCtx(), LogBSSCIFailedToUpdateSessionCounters,
			logger.FieldError, err,
			logger.FieldBsOpID, lastBsOpID,
			logger.FieldScOpID, lastScOpID)
	}
}
