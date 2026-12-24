package bssci

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// SendAttachPropagateToAll sends an endpoint's attachment to every
// propagation target (BSSCI §5.8, BSSCI-R1-5.3-03).
func (s *Server) SendAttachPropagateToAll(p AttachPropagate) []error {
	sessionIDs := s.admittedTargetIDs(noExcludedSession, p.Stations)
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
	if errors.Is(err, ErrAwaitingJoin) {
		return nil
	}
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
	sessionIDs := s.propagationTargetIDs(noExcludedSession)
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

// propagationTargets is the one place that decides which base stations are
// sent attach and detach propagates: every session that completed its
// handshake (BSSCI-R1-5.3-03), whichever tenant it serves, because the base
// stations of a service center form one radio network (RADIO §3.7.1.2). The
// excluded session, the station an over-the-air operation was heard at,
// already holds its outcome (BSSCI §5.8).
func (s *Server) propagationTargets(excluded string) []*Session {
	live := s.sessions.snapshot()
	targets := make([]*Session, 0, len(live))
	for _, session := range live {
		if session.HandshakeComplete && session.ID != excluded {
			targets = append(targets, session)
		}
	}
	return targets
}

// propagationTargetIDs lists the ids of the propagation targets.
func (s *Server) propagationTargetIDs(excluded string) []string {
	return s.admittedTargetIDs(excluded, nil)
}

// admittedTargetIDs lists the ids of the propagation targets whose tenant the
// filter admits; a nil filter admits every station.
func (s *Server) admittedTargetIDs(excluded string, admit StationFilter) []string {
	targets := s.propagationTargets(excluded)
	sessionIDs := make([]string, 0, len(targets))
	for _, session := range targets {
		if admit == nil || admit(resolvedTenant(session, s.tenantID)) {
			sessionIDs = append(sessionIDs, session.ID)
		}
	}
	return sessionIDs
}

// sendDetachPropagateTo sends the detPrp to each session.
func (s *Server) sendDetachPropagateTo(sessionIDs []string, endpoint PropagatedEndpoint) []error {
	return s.fanOut(sessionIDs, func(ctx context.Context, sessionID string) error {
		if err := s.sendDetachPropagate(ctx, sessionID, endpoint); !errors.Is(err, ErrDetachSuperseded) {
			return err
		}
		return nil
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
