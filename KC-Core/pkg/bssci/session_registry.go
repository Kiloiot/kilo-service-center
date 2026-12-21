package bssci

import (
	"context"
	"fmt"
	"sync"

	"github.com/google/uuid"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger" // Shared MIOTY helpers (FormatEUI64, EPStatus)
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/propagation"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// sessionRegistry is the live-session map keyed by session ID with its own
// lock, so handlers never hold the server lifecycle lock for a lookup.
type sessionRegistry struct {
	mu   sync.RWMutex
	byID map[string]*Session
	// approvals counts each station's network approval changes, so a connect
	// that read the approval before a change never goes live after it.
	approvals map[uint64]uint64
}

func newSessionRegistry() *sessionRegistry {
	return &sessionRegistry{byID: make(map[string]*Session), approvals: make(map[uint64]uint64)}
}

// approvalEpoch returns the station's current network approval epoch.
func (r *sessionRegistry) approvalEpoch(bsEui uint64) uint64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.approvals[bsEui]
}

// retireForApproval starts a new approval epoch for the station and
// unpublishes its sessions, returning them, in one critical section: no
// session the old approval admitted stays or goes live afterwards.
func (r *sessionRegistry) retireForApproval(bsEui uint64) []*Session {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.approvals[bsEui]++
	var retired []*Session
	for id, live := range r.byID {
		if live.BaseStationEUI == bsEui {
			retired = append(retired, live)
			delete(r.byID, id)
		}
	}
	return retired
}

func (r *sessionRegistry) get(id string) (*Session, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	session, ok := r.byID[id]
	return session, ok
}

// remove unpublishes a session and reports whether it was the live one.
func (r *sessionRegistry) remove(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, live := r.byID[id]
	delete(r.byID, id)
	return live
}

// byEUI returns the first live session for the base station that passes
// accept, or nil.
func (r *sessionRegistry) byEUI(bsEui uint64, accept func(*Session) bool) *Session {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, session := range r.byID {
		if session.BaseStationEUI == bsEui && (accept == nil || accept(session)) {
			return session
		}
	}
	return nil
}

// snapshot copies the live sessions out of the lock so callers can iterate
// and log without holding it.
func (r *sessionRegistry) snapshot() []*Session {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Session, 0, len(r.byID))
	for _, session := range r.byID {
		out = append(out, session)
	}
	return out
}

// displace publishes session as the only live session for its base station
// and returns the sessions it evicted. Eviction and publication share one
// critical section so a by-EUI lookup never resolves to the connection being
// replaced. A session whose station's approval changed since its connect read
// it is refused and nothing changes.
func (r *sessionRegistry) displace(session *Session) ([]*Session, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.approvals[session.BaseStationEUI] != session.approvalEpoch {
		return nil, false
	}
	var displaced []*Session
	for id, live := range r.byID {
		if id != session.ID && live.BaseStationEUI == session.BaseStationEUI {
			displaced = append(displaced, live)
			delete(r.byID, id)
		}
	}
	r.byID[session.ID] = session
	return displaced, true
}

// PropagationTargetCount counts the stations an endpoint the tenant owns is
// propagated to, which the attachment operation events report.
func (s *Server) PropagationTargetCount(endpointTenantID int64) int {
	return len(s.propagationTargets(noExcludedSession, attachmentAudience(endpointTenantID)))
}

// Keys of the session snapshot GetConnectedSessions emits.
const (
	SessionKeyID                = "id"
	SessionKeyBaseStationEUI    = "baseStationEui"
	SessionKeyConnected         = "connected"
	SessionKeyLastSeen          = "lastSeen"
	SessionKeyVendor            = "vendor"
	SessionKeyModel             = "model"
	SessionKeyName              = "name"
	SessionKeyClientVersion     = "clientVersion"
	SessionKeyNegotiatedVersion = "negotiatedVersion"
	SessionKeyBidirectional     = "bidirectional"
	SessionKeyHandshakeComplete = "handshakeComplete"
	SessionKeyResolvedTenantID  = "resolvedTenantID"
	SessionKeyOrganizationID    = "organizationID"
)

// GetConnectedSessions returns information about all connected sessions
func (s *Server) GetConnectedSessions() []map[string]interface{} {
	live := s.sessions.snapshot()
	sessions := make([]map[string]interface{}, 0, len(live))
	for _, session := range live {
		sessions = append(sessions, map[string]interface{}{
			SessionKeyID:                session.ID,
			SessionKeyBaseStationEUI:    session.BaseStationEUI,
			SessionKeyConnected:         session.Connected,
			SessionKeyLastSeen:          session.LastSeen,
			SessionKeyVendor:            session.Vendor,
			SessionKeyModel:             session.Model,
			SessionKeyName:              session.Name,
			SessionKeyClientVersion:     session.ClientVersion,
			SessionKeyNegotiatedVersion: session.NegotiatedVersion,
			SessionKeyBidirectional:     session.Bidirectional,
			SessionKeyHandshakeComplete: session.HandshakeComplete,
			SessionKeyResolvedTenantID:  session.ResolvedTenantID,
			SessionKeyOrganizationID:    session.OrganizationID.String(),
		})
	}

	return sessions
}

// GetSessionByEUI returns a session for a given base station EUI
// Returns nil if no connected session exists for the given EUI
func (s *Server) GetSessionByEUI(bsEui uint64) interface{} {
	session := s.sessions.byEUI(bsEui, func(session *Session) bool { return session.HandshakeComplete })
	if session == nil {
		// A typed nil must not escape as a non-nil interface value.
		return nil
	}
	return session
}

// publishLiveSession makes session the only live session for its base station
// and tears down the connections it displaced. It refuses a session whose
// station's network approval changed since its connect read it.
func (s *Server) publishLiveSession(ctx context.Context, session *Session) error {
	displaced, published := s.sessions.displace(session)
	if !published {
		return ErrStationApprovalChanged
	}
	for _, stale := range displaced {
		s.logger.WarnContext(ctx, LogBSSCIDisplacedLiveSessionForBaseStation,
			logger.FieldEui, session.BaseStationEUI,
			logger.FieldDisplacedSessionID, stale.ID,
			logger.FieldSessionID, session.ID)
		s.sessionSvc.RemoveSession(stale)
		if stale.Conn != nil {
			if err := stale.Conn.Close(); err != nil {
				s.logger.WarnContext(ctx, LogBSSCIFailedToCloseDisplacedSessionConnection,
					logger.FieldError, err,
					logger.FieldDisplacedSessionID, stale.ID)
			}
		}
	}
	return nil
}

// CloseSessionByEUI closes the live session of the base station with the
// given EUI and reports whether it held one. It terminates the DB session,
// removes the session from the live maps and closes the connection, so a
// station whose EUI changed keeps no session under its old identity and a
// deleted station keeps none at all.
func (s *Server) CloseSessionByEUI(ctx context.Context, eui uint64) bool {
	targetSession := s.sessions.byEUI(eui, nil)
	if targetSession == nil {
		return false
	}
	s.sessions.remove(targetSession.ID)
	s.closeRetiredSession(ctx, targetSession)
	return true
}

// EndSessionsForApproval ends every session of the base station after its
// approval for the shared network changed and reports whether it held one.
// Each ended session is terminated, so the station's next connect starts a
// new session under the new approval, and a connect still in progress is
// refused before it goes live.
func (s *Server) EndSessionsForApproval(ctx context.Context, eui uint64) bool {
	retired := s.sessions.retireForApproval(eui)
	for _, session := range retired {
		s.closeRetiredSession(ctx, session)
		s.takeStationOffline(ctx, session)
	}
	return len(retired) > 0
}

// closeRetiredSession terminates an unpublished session's DB record, drops it
// from the resume index and closes its connection to trigger cleanup.
func (s *Server) closeRetiredSession(ctx context.Context, session *Session) {
	s.logger.InfoContext(ctx, LogBSSCIClosingRetiredStationSession,
		logger.FieldEui, session.BaseStationEUI,
		logger.FieldSessionID, session.ID)

	if session.DbSessionID != 0 && s.sessionSvc != nil {
		if err := s.sessionSvc.TerminateSession(ctx, session); err != nil {
			s.logger.WarnContext(ctx, LogBSSCIFailedToTerminateRetiredStationSession,
				logger.FieldError, err,
				logger.FieldSessionID, session.DbSessionID)
		}
	}
	if s.sessionSvc != nil {
		s.sessionSvc.RemoveSession(session)
	}
	if session.Conn != nil {
		if err := session.Conn.Close(); err != nil {
			s.logger.WarnContext(ctx, LogBSSCIFailedToCloseRetiredStationConnection,
				logger.FieldError, err,
				logger.FieldSessionID, session.ID)
		}
	}
}

// takeStationOffline retires the online status a connection took, which its
// own teardown no longer does once the session is unpublished.
func (s *Server) takeStationOffline(ctx context.Context, session *Session) {
	if s.connectionRegistry == nil {
		return
	}
	euiBytes := mioty.EUI64(session.BaseStationEUI).ToBytes()
	if err := s.connectionRegistry.DisconnectBaseStationIfCurrent(ctx, euiBytes, session.ID); err != nil {
		s.logger.ErrorContext(ctx, LogBSSCIFailedToUpdateOfflineStatus,
			logger.FieldEui, session.BaseStationEUI,
			logger.FieldError, err)
	}
}

// ConnectedStations lists the EUIs of the base stations with a completed
// handshake on this service center.
func (s *Server) ConnectedStations() []uint64 {
	live := s.sessions.snapshot()
	stations := make([]uint64, 0, len(live))
	for _, session := range live {
		if session.HandshakeComplete {
			stations = append(stations, session.BaseStationEUI)
		}
	}
	return stations
}

// ConnectedSessionsSnapshot returns snapshots of the propagation targets of
// an endpoint the tenant owns, which the SCACI pre-attachment sends its attPrp
// to (BSSCI §5.8-5.8.3). Implements SessionSnapshotProvider.
func (s *Server) ConnectedSessionsSnapshot(endpointTenantID int64) []propagation.BaseStationSession {
	return s.propagationSnapshot(noExcludedSession, endpointTenantID)
}

// propagationSnapshot returns snapshots of the propagation targets of an
// endpoint the tenant owns, leaving out the excluded session.
func (s *Server) propagationSnapshot(excluded string, endpointTenantID int64) []propagation.BaseStationSession {
	targets := s.propagationTargets(excluded, attachmentAudience(endpointTenantID))
	snapshots := make([]propagation.BaseStationSession, 0, len(targets))
	for _, session := range targets {
		var orgIDStr *string
		if session.OrganizationID != uuid.Nil {
			orgStr := session.OrganizationID.String()
			orgIDStr = &orgStr
		}

		snapshots = append(snapshots, propagation.BaseStationSession{
			ID:                session.ID,
			BaseStationEUI:    session.BaseStationEUI,
			TenantID:          session.ResolvedTenantID,
			OrganizationID:    orgIDStr,
			HandshakeComplete: session.HandshakeComplete,
			Reach:             s.reachOf(session),
		})
	}
	return snapshots
}

// selectBidirectionalSession picks the bidirectional session of the tenant's
// own base station a UL data transmission goes through (BSSCI §5.11, SCACI
// §3.9.1): the requested station's, or the tenant's lowest-EUI one when none
// is requested. A requested station of another tenant is refused with
// ErrBaseStationTenantMismatch.
func (s *Server) selectBidirectionalSession(tenantID int64, targetBsEui *uint64) (sessionID string, actualBsEui uint64, err error) {
	live := s.sessions.snapshot()

	if targetBsEui != nil {
		for _, session := range live {
			if session.BaseStationEUI != *targetBsEui || !session.HandshakeComplete || !session.Bidirectional {
				continue
			}
			if !session.ownedBy(tenantID) {
				s.logger.WarnContext(s.sessionContext(session), LogBSSCIBaseStationTenantMismatch,
					logger.FieldSessionID, session.ID,
					logger.FieldTenantID, tenantID,
					logger.FieldRequestedBsEui, mioty.FormatEUI64(*targetBsEui))
				return "", 0, ErrBaseStationTenantMismatch
			}
			return session.ID, session.BaseStationEUI, nil
		}
		return "", 0, fmt.Errorf("%s %s: %w", ResolveErrorMessage(errBaseStationNotRegistered), mioty.FormatEUI64(*targetBsEui), ErrBaseStationUnavailable)
	}

	// Lowest EUI wins so the choice does not depend on map iteration order.
	var candidateSid string
	var candidateBsEui uint64
	for _, session := range live {
		if !session.HandshakeComplete || !session.Bidirectional || !session.ownedBy(tenantID) {
			continue
		}
		if candidateSid == "" || session.BaseStationEUI < candidateBsEui {
			candidateSid = session.ID
			candidateBsEui = session.BaseStationEUI
		}
	}
	if candidateSid == "" {
		return "", 0, ErrNoBidirectionalBaseStations
	}
	return candidateSid, candidateBsEui, nil
}

// FindSessionForEndpointAttachment implements SessionDirectory.FindSessionForEndpointAttachment
//
// This method supports roaming scenarios by locating a base station session without
// enforcing tenant ownership. The caller MUST validate endpoint ownership before calling.
//
// SECURITY: This method assumes the caller (e.g., QueryDLRXStatus, which locates the endpoint under the requesting tenant)
// has already validated that the requesting tenant owns the endpoint. It finds the base station
// session regardless of which tenant owns the base station, enabling roaming support:
// "All base stations on a server form a shared RF mesh. Any station accepts traffic from any endpoint."
//
// Validates:
//   - HandshakeComplete (BSSCI §5.3 requirement)
//   - Bidirectional capability (DL operation requirement)
//   - Session exists
//
// Returns:
//   - sessionID: Internal session identifier
//   - error: ErrSessionNotFound, ErrSessionNotReady, ErrSessionNotBidirectional
func (s *Server) FindSessionForEndpointAttachment(bsEui uint64) (sessionID string, err error) {
	// Search for session with matching BS EUI
	for _, session := range s.sessions.snapshot() {
		sid := session.ID
		if session.BaseStationEUI == bsEui {
			// Validate session handshake is complete per BSSCI §5.3
			if !session.HandshakeComplete {
				ctx := s.sessionContext(session)
				s.logger.WarnContext(ctx, LogBSSCISessionNotReady,
					logger.FieldSessionID, sid,
					logger.FieldBsEui, mioty.FormatEUI64(bsEui),
					logger.FieldReason, reasonHandshakeIncomplete)
				return "", fmt.Errorf("%s %s: %w",
					ResolveErrorMessage(errSessionNotReady), mioty.FormatEUI64(bsEui), ErrSessionNotReady)
			}

			// Validate session supports bidirectional operations
			if !session.Bidirectional {
				ctx := s.sessionContext(session)
				s.logger.WarnContext(ctx, LogBSSCISessionNotBidirectional,
					logger.FieldSessionID, sid,
					logger.FieldBsEui, mioty.FormatEUI64(bsEui),
					logger.FieldBidirectional, session.Bidirectional)
				return "", fmt.Errorf("%s %s: %w",
					ResolveErrorMessage(errSessionNotBidirectional), mioty.FormatEUI64(bsEui), ErrSessionNotBidirectional)
			}

			// Session is suitable for DL operations
			return sid, nil
		}
	}

	// Base station not found in connected sessions
	s.logger.DebugContext(s.ctx, LogBSSCISessionNotFound,
		logger.FieldBsEui, mioty.FormatEUI64(bsEui),
		logger.FieldReason, reasonNotConnected)
	return "", fmt.Errorf("%s %s: %w",
		ResolveErrorMessage(errSessionNotFound), mioty.FormatEUI64(bsEui), ErrSessionNotFound)
}
