package bssciservices

import (
	"context"
	"errors"
	"fmt"
	"sync"

	pkgbssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/propagation"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

// propagationService implements propagation.Service.
type propagationService struct {
	endpoints  EndpointDirectory
	holdings   StationHoldingsReader
	sender     StationPropagator
	reach      StationReach
	logger     logger.Logger
	reconciles chan struct{}
	running    sync.Map
}

// NewPropagationService creates a new propagation service instance
func NewPropagationService(
	endpoints EndpointDirectory,
	holdings StationHoldingsReader,
	sender StationPropagator,
	reach StationReach,
	logger logger.Logger,
) propagation.Service {
	return &propagationService{
		endpoints:  endpoints,
		holdings:   holdings,
		sender:     sender,
		reach:      reach,
		logger:     logger,
		reconciles: make(chan struct{}, maxConcurrentReconciles),
	}
}

// TriggerEndpointPropagate sends the endpoint's attachment to every station
// session it is given, whichever tenant each serves: the base stations of the
// service center form one radio network (RADIO §3.7.1.2, BSSCI §5.8).
// Context must already carry the endpoint owner's tenant and organization.
func (s *propagationService) TriggerEndpointPropagate(
	ctx context.Context,
	endpointID int64,
	activeSessions []propagation.BaseStationSession,
) error {
	tenantID, err := pkgcontext.GetTenantID(ctx)
	if err != nil {
		return fmt.Errorf(errFmtPropagationTenant, endpointID, err)
	}
	endpoint, err := s.endpoints.GetByID(ctx, endpointID, tenantID)
	if err != nil {
		return fmt.Errorf(errFmtFetchEndpoint, endpointID, err)
	}

	reaches := s.reach.For(endpoint)
	sessionIDs := make([]string, 0, len(activeSessions))
	for _, sess := range activeSessions {
		if reaches(sess.TenantID) {
			sessionIDs = append(sessionIDs, sess.ID)
		}
	}
	errs := s.sender.SendAttachPropagateToSessions(ctx, sessionIDs, endpoint)
	for _, err := range errs {
		s.logger.WarnContext(ctx, pkgbssci.LogBSSCIFailedToPropagateToSession,
			logger.FieldEndpointID, endpoint.ID,
			logger.FieldError, err.Error())
	}

	s.logger.InfoContext(ctx, pkgbssci.LogBSSCIEndpointPropagationCompleted,
		logger.FieldEndpointID, endpoint.ID,
		logger.FieldPropagatedCount, len(sessionIDs)-len(errs),
		logger.FieldTotalSessions, len(activeSessions),
		logger.FieldErrors, len(errs))

	return aggregateErrors(errs)
}

// ReconcileBaseStation sends a connecting base station what it lacks: the
// attPrp of every decision in force it has not confirmed, and the detPrp of
// every endpoint it holds and is no longer to hold (BSSCI §5.8, §5.9, RADIO
// §3.7.1.2). A station that resumed its session kept what it confirmed (BSSCI
// §3); a session whose held state is not known may hold any endpoint, and
// becomes known in the first run that has nothing left to send. What is already
// in flight on the session is not sent again. Endpoints are read a page at a
// time, and a decision superseded after its page was read is not sent. At most
// maxConcurrentReconciles reconciliations read pages at once. A session is
// never reconciled by two runs at once: a run that finds one in progress ends
// with propagation.ErrReconcileInProgress.
func (s *propagationService) ReconcileBaseStation(
	ctx context.Context,
	session propagation.BaseStationSession,
	_ *models.BaseStation,
) error {
	if _, busy := s.running.LoadOrStore(session.ID, struct{}{}); busy {
		return propagation.ErrReconcileInProgress
	}
	defer s.running.Delete(session.ID)
	select {
	case s.reconciles <- struct{}{}:
		defer func() { <-s.reconciles }()
	case <-ctx.Done():
		return ctx.Err()
	}
	s.logger.InfoContext(ctx, pkgbssci.LogBSSCIStartingBaseStationReconciliation,
		logger.FieldSessionIDSnake, session.ID,
		logger.FieldBsEuiSnake, session.BaseStationEUI,
		logger.FieldTenantIDSnake, session.TenantID)

	known, err := s.stateKnown(ctx, session)
	if err != nil {
		return err
	}
	open, err := s.sender.OpenPropagations(ctx, session.ID)
	if err != nil {
		return fmt.Errorf(errFmtReadOpenPropagations, session.ID, err)
	}
	var tally reconcileTally
	if err := s.eachPage(ctx, session, known, open, &tally); err != nil {
		return err
	}
	if err := s.detachRemoved(ctx, session, open, &tally); err != nil {
		return err
	}
	if !known && tally.sent == 0 && len(open) == 0 && len(tally.errs) == 0 {
		if err := s.holdings.MarkStationSynchronized(ctx, session.DatabaseSessionID); err != nil {
			return fmt.Errorf(errFmtMarkStationSynchronized, session.ID, err)
		}
	}

	s.logger.InfoContext(ctx, pkgbssci.LogBSSCIBaseStationReconciliationCompleted,
		logger.FieldSessionIDSnake, session.ID,
		logger.FieldBsEuiSnake, session.BaseStationEUI,
		logger.FieldReconciledCount, tally.sent,
		logger.FieldTotalEndpoints, tally.sent+len(tally.errs),
		logger.FieldErrors, len(tally.errs))

	return aggregateErrors(tally.errs)
}

// reconcileTally counts what one reconciliation sent and the sends that failed.
type reconcileTally struct {
	sent int
	errs []error
}

// add counts one send; a detach a later decision superseded was neither sent nor failed.
func (t *reconcileTally) add(err error) {
	switch {
	case err == nil:
		t.sent++
	case !errors.Is(err, pkgbssci.ErrDetachSuperseded):
		t.errs = append(t.errs, err)
	}
}

// stateKnown reports whether the service center knows what the station
// holds: a new session holds nothing, a resumed one is known once a
// synchronization found nothing left to send, open or failing.
func (s *propagationService) stateKnown(ctx context.Context, session propagation.BaseStationSession) (bool, error) {
	if !session.Resumed {
		return true, nil
	}
	known, err := s.holdings.StationStateKnown(ctx, session.DatabaseSessionID)
	if err != nil {
		return false, fmt.Errorf(errFmtReadStationHoldings, session.ID, err)
	}
	return known, nil
}

// detachRemoved sends the detPrp of the endpoints removed while the station held them.
func (s *propagationService) detachRemoved(ctx context.Context, session propagation.BaseStationSession, open []pkgbssci.OpenPropagation, tally *reconcileTally) error {
	removed, err := s.holdings.StationRemovedEndpoints(ctx, session.DatabaseSessionID)
	if err != nil {
		return fmt.Errorf(errFmtReadStationHoldings, session.ID, err)
	}
	for _, endpoint := range removed {
		if openRemoval(open, endpoint.EUI) {
			continue
		}
		propagate := pkgbssci.PropagatedEndpoint{EUI: endpoint.EUI.ToUint64(), TenantID: endpoint.TenantID}
		tally.add(s.sender.SendDetachPropagate(session.ID, propagate))
	}
	return nil
}

func openRemoval(open []pkgbssci.OpenPropagation, eui models.EUI) bool {
	for _, propagate := range open {
		if propagate.Decision == models.DecisionDetached && propagate.EUI == eui.ToUint64() {
			return true
		}
	}
	return false
}

// eachPage sends the work of every page of candidates; a failed send is
// logged and counted and the next endpoint is still sent, a failed read ends
// the reconciliation.
func (s *propagationService) eachPage(ctx context.Context, session propagation.BaseStationSession, known bool, open []pkgbssci.OpenPropagation, tally *reconcileTally) error {
	var afterID int64
	for {
		page, err := s.endpoints.ListStationCandidates(ctx, session.DatabaseSessionID, !known, afterID, reconcilePageSize)
		if err != nil {
			return fmt.Errorf(errFmtFetchStationCandidates, session.ID, err)
		}
		held, err := s.holdingsOf(ctx, session, known, page.Endpoints)
		if err != nil {
			return err
		}
		reaches := func(endpoint *models.EndPoint) bool { return s.reach.For(endpoint)(session.TenantID) }
		for _, action := range stationWork(page.Endpoints, reaches, held, open) {
			err := s.send(ctx, session, action)
			tally.add(err)
			if err != nil && !errors.Is(err, pkgbssci.ErrDetachSuperseded) {
				s.logger.WarnContext(ctx, pkgbssci.LogBSSCIReconciliationPropagateFailed,
					logger.FieldEndpointID, action.endpoint.ID,
					logger.FieldSessionIDSnake, session.ID,
					logger.FieldBsEuiSnake, session.BaseStationEUI,
					logger.FieldError, err.Error())
			}
		}
		if page.NextAfterID == 0 {
			return nil
		}
		afterID = page.NextAfterID
	}
}

// holdingsOf reads what the station confirmed for the endpoints of one page.
func (s *propagationService) holdingsOf(ctx context.Context, session propagation.BaseStationSession, known bool, endpoints []*models.EndPoint) (stationHoldings, error) {
	held := stationHoldings{confirmed: make(map[int64]models.StationAttachment, len(endpoints)), known: known}
	if len(endpoints) == 0 {
		return held, nil
	}
	ids := make([]int64, 0, len(endpoints))
	for _, endpoint := range endpoints {
		ids = append(ids, endpoint.ID)
	}
	confirmed, err := s.holdings.StationAttachmentsOf(ctx, session.DatabaseSessionID, ids)
	if err != nil {
		return stationHoldings{}, fmt.Errorf(errFmtReadStationHoldings, session.ID, err)
	}
	for _, attachment := range confirmed {
		held.confirmed[*attachment.EndpointID] = attachment
	}
	return held, nil
}

// send writes one propagate to the station's session.
func (s *propagationService) send(ctx context.Context, session propagation.BaseStationSession, action syncAction) error {
	if action.decision == models.DecisionAttached {
		return s.sender.SendAttachPropagateBySessionID(ctx, session.ID, action.endpoint)
	}
	return s.sender.SendDetachPropagate(session.ID, pkgbssci.PropagatedEndpointOf(action.endpoint))
}

// aggregateErrors combines multiple errors into a single error.
// Returns nil if no errors occurred.
func aggregateErrors(errs []error) error {
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf(errFmtAggregateFailures,
		pkgbssci.ResolveErrorMessage(pkgbssci.ErrPropagationBroadcastFailure),
		len(errs), errs[0])
}
