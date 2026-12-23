package bssci

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/propagation"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// SendAttachPropagateToAll sends an endpoint's attachment to every
// propagation target (BSSCI §5.8, BSSCI-R1-5.3-03).
func (s *Server) SendAttachPropagateToAll(p AttachPropagate) []error {
	sessionIDs := s.propagationTargetIDs(noExcludedSession, attachmentAudience(p.Endpoint.TenantID))
	if len(sessionIDs) == 0 {
		s.logger.WarnContext(s.safeCtx(), LogBSSCINoConnectedBaseStationsForAttachPropagate,
			logger.FieldEndpointEUI, p.Endpoint.EUI)
		return s.propagationWithoutStations(stationlessPropagation{
			endpoint:       p.Endpoint,
			eventType:      EventTypeAttachOperationFailed,
			titleFormat:    titleAttachPropagateFailedFormat,
			description:    eventDescNoBSForAttachPropagate,
			details:        map[string]interface{}{models.EventDetailKeyShortAddr: p.ShAddr},
			eventFailedLog: LogBSSCIFailedToCreateAttachFailedEvent,
		})
	}

	return s.sendAttachPropagateTo(sessionIDs, p)
}

// SendAttachPropagateToSessions sends a stored endpoint's attachment decision
// to the given sessions at once (BSSCI §5.8).
func (s *Server) SendAttachPropagateToSessions(ctx context.Context, sessionIDs []string, endpoint *models.EndPoint) []error {
	nwkSnKey, err := s.sessionKeys.NetworkSessionKey(ctx, endpoint)
	if err != nil {
		return []error{fmt.Errorf("%s: %w", ResolveErrorMessage(errNetworkSessionKeyUnavailable), err)}
	}
	return s.sendAttachPropagateTo(sessionIDs, AttachPropagateOf(endpoint, nwkSnKey))
}

// sendAttachPropagateTo sends the attPrp to each session.
func (s *Server) sendAttachPropagateTo(sessionIDs []string, p AttachPropagate) []error {
	return s.fanOut(sessionIDs, func(ctx context.Context, sessionID string) error {
		return s.sendAttachPropagate(ctx, sessionID, p)
	})
}

// SendDetachPropagateToAll sends an endpoint's detachment to every
// propagation target (BSSCI §5.9, BSSCI-R1-5.3-03).
func (s *Server) SendDetachPropagateToAll(endpoint PropagatedEndpoint) []error {
	sessionIDs := s.propagationTargetIDs(noExcludedSession, detachmentAudience(endpoint.TenantID))
	if len(sessionIDs) == 0 {
		s.logger.WarnContext(s.safeCtx(), LogBSSCINoConnectedBaseStationsForDetachPropagate,
			logger.FieldEndpointEUI, endpoint.EUI)
		return s.propagationWithoutStations(stationlessPropagation{
			endpoint:       endpoint,
			eventType:      EventTypeDetachOperationFailed,
			titleFormat:    titleDetachPropagateFailedFormat,
			description:    eventDescNoBSForDetachPropagate,
			eventFailedLog: LogBSSCIFailedToCreateDetachFailedEvent,
		})
	}
	return s.sendDetachPropagateTo(sessionIDs, endpoint)
}

// noExcludedSession names no session to leave out of a fan-out.
const noExcludedSession = ""

// audience reports whether a station of the reach may be sent a propagate.
type audience func(propagation.Reach) bool

// attachmentAudience admits the stations that may be sent the attachment, and
// so the session key, of an endpoint the tenant owns.
func attachmentAudience(endpointTenantID int64) audience {
	return func(reach propagation.Reach) bool { return reach.Includes(endpointTenantID) }
}

// detachmentAudience admits the stations that may be sent the detachment of
// an endpoint the tenant owns, or no tenant any longer.
func detachmentAudience(endpointTenantID int64) audience {
	return func(reach propagation.Reach) bool { return reach.IncludesDetachment(endpointTenantID) }
}

// propagationTargets decides which base stations are sent a propagate: every
// session that completed its handshake (BSSCI-R1-5.3-03) the audience admits.
// The excluded session, the station an over-the-air operation was heard at,
// already holds its outcome (BSSCI §5.8).
func (s *Server) propagationTargets(excluded string, admits audience) []*Session {
	live := s.sessions.snapshot()
	targets := make([]*Session, 0, len(live))
	for _, session := range live {
		if session.HandshakeComplete && session.ID != excluded && admits(s.reachOf(session)) {
			targets = append(targets, session)
		}
	}
	return targets
}

// propagationTargetIDs lists the ids of the propagation targets.
func (s *Server) propagationTargetIDs(excluded string, admits audience) []string {
	targets := s.propagationTargets(excluded, admits)
	sessionIDs := make([]string, 0, len(targets))
	for _, session := range targets {
		sessionIDs = append(sessionIDs, session.ID)
	}
	return sessionIDs
}

// reachOf is the set of endpoints the session may be sent attachments for:
// every tenant's when its station was approved for the shared network as it
// connected, otherwise only its own tenant's (RADIO §3.7.1.2, BSSCI §5.8).
func (s *Server) reachOf(session *Session) propagation.Reach {
	return propagation.NewReach(session.NetworkApproved, resolvedTenant(session, s.tenantID))
}

// sendDetachPropagateTo sends the detPrp to each session.
func (s *Server) sendDetachPropagateTo(sessionIDs []string, endpoint PropagatedEndpoint) []error {
	return s.fanOut(sessionIDs, func(ctx context.Context, sessionID string) error {
		return s.sendDetachPropagate(ctx, sessionID, endpoint)
	})
}

// fanOut sends to the sessions on at most propagateFanoutWorkers workers,
// each send bounded by propagateStationTimeout, and returns the failures.
func (s *Server) fanOut(sessionIDs []string, send func(ctx context.Context, sessionID string) error) []error {
	var (
		mu   sync.Mutex
		errs []error
		wg   sync.WaitGroup
	)
	queue := make(chan string)
	for worker := 0; worker < min(propagateFanoutWorkers, len(sessionIDs)); worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for sessionID := range queue {
				ctx, cancel := context.WithTimeout(s.safeCtx(), propagateStationTimeout)
				err := send(ctx, sessionID)
				cancel()
				if err != nil {
					mu.Lock()
					errs = append(errs, fmt.Errorf(errFmtSessionWrap, sessionID, err))
					mu.Unlock()
				}
			}
		}()
	}
	for _, sessionID := range sessionIDs {
		queue <- sessionID
	}
	close(queue)
	wg.Wait()
	return errs
}

// stationlessPropagation is a propagation no connected base station can
// receive, as its failure event describes it.
type stationlessPropagation struct {
	endpoint       PropagatedEndpoint
	eventType      string
	titleFormat    string
	description    string
	details        map[string]interface{}
	eventFailedLog string
}

// propagationWithoutStations fails a propagation no connected base station
// can receive and records its failure event for the endpoint's owner.
func (s *Server) propagationWithoutStations(p stationlessPropagation) []error {
	s.recordStationlessPropagation(p)
	return []error{fmt.Errorf("%s", ResolveErrorMessage(errNoConnectedBaseStations))}
}

// recordStationlessPropagation records the failure event, which names the
// endpoint, for the tenant that owns it; an endpoint no tenant owns is only
// logged, so no tenant is shown another's EUI.
func (s *Server) recordStationlessPropagation(p stationlessPropagation) {
	epEUI := mioty.FormatEUI64(p.endpoint.EUI)
	if !p.endpoint.hasOwner() {
		s.logger.WarnContext(s.safeCtx(), LogBSSCIStationlessPropagationOwnerUnresolved, logger.FieldEpEui, epEUI)
		return
	}
	ownerCtx, _ := s.endpointOwnerContext(p.endpoint.TenantID)

	details := map[string]interface{}{
		models.EventDetailKeyEpEui:  epEUI,
		models.EventDetailKeyReason: eventReasonNoConnectedBS,
	}
	for key, value := range p.details {
		details[key] = value
	}
	detailsJSON, err := json.Marshal(details)
	if err != nil {
		s.logger.WarnContext(ownerCtx, p.eventFailedLog, logger.FieldError, err)
		return
	}

	if err := s.eventStore.CreateEvent(ownerCtx, &models.SystemEvent{
		TenantID:    fmt.Sprintf("%d", p.endpoint.TenantID),
		EventType:   p.eventType,
		Category:    mioty.CategoryEndpoint,
		Severity:    SeverityError,
		Title:       fmt.Sprintf(p.titleFormat, epEUI),
		Description: p.description,
		Details:     detailsJSON,
		Status:      EventStatusNew,
		SourceType:  mioty.SourceTypeEndpoint,
		SourceName:  epEUI,
		CreatedAt:   s.clock.Now(),
	}); err != nil {
		s.logger.WarnContext(ownerCtx, p.eventFailedLog, logger.FieldError, err)
	}
}
