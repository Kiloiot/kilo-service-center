package bssciservices

import (
	"context"
	"fmt"
	"time"

	pkgbssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	pkgendpoint "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/endpoint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/propagation"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

// propagationService implements propagation.Service.
type propagationService struct {
	endpointRepo EndpointDirectory
	sender       StationPropagator
	logger       logger.Logger
	reconciles   chan struct{}
}

// NewPropagationService creates a new propagation service instance
func NewPropagationService(
	endpointRepo EndpointDirectory,
	sender StationPropagator,
	logger logger.Logger,
) propagation.Service {
	return &propagationService{
		endpointRepo: endpointRepo,
		sender:       sender,
		logger:       logger,
		reconciles:   make(chan struct{}, maxConcurrentReconciles),
	}
}

// TriggerEndpointPropagate sends the endpoint's attachment to every station
// session it is given; each send refuses a station whose reach does not
// include the endpoint (RADIO §3.7.1.2, BSSCI §3.8).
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
	endpoint, err := s.endpointRepo.GetByID(ctx, endpointID, tenantID)
	if err != nil {
		return fmt.Errorf(errFmtFetchEndpoint, endpointID, err)
	}

	sessionIDs := make([]string, 0, len(activeSessions))
	for _, sess := range activeSessions {
		sessionIDs = append(sessionIDs, sess.ID)
	}
	errs := s.sender.SendAttachPropagateToSessions(ctx, sessionIDs, endpoint)
	for _, err := range errs {
		s.logger.WarnContext(ctx, pkgbssci.LogBSSCIFailedToPropagateToSession,
			logger.FieldEndpointID, endpoint.ID,
			logger.FieldError, err.Error())
	}

	s.logger.InfoContext(ctx, pkgbssci.LogBSSCIEndpointPropagationCompleted,
		logger.FieldEndpointID, endpoint.ID,
		logger.FieldPropagatedCount, len(activeSessions)-len(errs),
		logger.FieldTotalSessions, len(activeSessions),
		logger.FieldErrors, len(errs))

	return aggregateErrors(errs)
}

// ReconcileBaseStation sends a connecting base station attPrp for the
// endpoints in its reach the service center holds attached, bidirectional
// and unidirectional alike (BSSCI §3.8, RADIO §3.7.1.2). A station that
// resumed its session kept the endpoints it held (BSSCI §1): it is sent attPrp
// only for the attachments it missed and detPrp for every endpoint detached
// while it was away (BSSCI §3.9). Endpoints are read a page at a time, and an
// attachment or detachment superseded after its page was read is not sent.
// At most maxConcurrentReconciles reconciliations read pages at once.
func (s *propagationService) ReconcileBaseStation(
	ctx context.Context,
	session propagation.BaseStationSession,
	_ *models.BaseStation,
) error {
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

	var tally reconcileTally
	err := s.eachPage(ctx, s.attachmentPages(session), func(endpoint *models.EndPoint) error {
		return s.sender.SendAttachPropagateBySessionID(ctx, session.ID, endpoint)
	}, session, &tally)
	if err == nil && session.Resumed {
		err = s.eachPage(ctx, s.detachmentPages(session), func(endpoint *models.EndPoint) error {
			return s.sender.SendDetachPropagate(session.ID, pkgbssci.PropagatedEndpointOf(endpoint))
		}, session, &tally)
	}
	if err != nil {
		return err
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

// endpointPage reads the page of endpoints after afterID, at most limit of them.
type endpointPage func(ctx context.Context, afterID int64, limit int) (models.EndpointPage, error)

// eachPage sends every endpoint of every page through send; a failed send is
// logged and counted, a failed read ends the reconciliation.
func (s *propagationService) eachPage(
	ctx context.Context,
	read endpointPage,
	send func(*models.EndPoint) error,
	session propagation.BaseStationSession,
	tally *reconcileTally,
) error {
	var afterID int64
	for {
		page, err := read(ctx, afterID, reconcilePageSize)
		if err != nil {
			return err
		}
		for _, endpoint := range page.Endpoints {
			if err := send(endpoint); err != nil {
				s.logger.WarnContext(ctx, pkgbssci.LogBSSCIReconciliationPropagateFailed,
					logger.FieldEndpointID, endpoint.ID,
					logger.FieldSessionIDSnake, session.ID,
					logger.FieldBsEuiSnake, session.BaseStationEUI,
					logger.FieldError, err.Error())
				tally.errs = append(tally.errs, err)
				continue
			}
			tally.sent++
		}
		if page.NextAfterID == 0 {
			return nil
		}
		afterID = page.NextAfterID
	}
}

// attachmentPages reads the attached endpoints in the station's reach: every
// tenant's, or only its own tenant's when it is not approved for the shared
// network. A resumed station kept the attachments it held and the
// downlinks it queued for them, which an attPrp for a held endpoint makes it
// discard: it is sent only the endpoints attached after its connection was
// lost, or all of them when that time is unknown. A new session holds none.
func (s *propagationService) attachmentPages(station propagation.BaseStationSession) endpointPage {
	return func(ctx context.Context, afterID int64, limit int) (models.EndpointPage, error) {
		var (
			page models.EndpointPage
			err  error
		)
		if station.Resumed && station.DisconnectedAt != nil {
			page, err = s.changedSince(ctx, station.Reach, pkgbssci.EndpointStatusAttached, station.DisconnectedAt, afterID, limit)
		} else {
			page, err = s.byStatus(ctx, station.Reach, pkgbssci.EndpointStatusAttached, afterID, limit)
		}
		if err != nil {
			return models.EndpointPage{}, fmt.Errorf(errFmtFetchAttachedEndpoints, station.ID, err)
		}
		return page, nil
	}
}

// detachmentPages reads the endpoints in the station's reach a resumed
// station may still hold although the service center detached them: those
// whose detachment was decided after its connection was lost, or every
// recorded detachment when that time is unknown.
func (s *propagationService) detachmentPages(station propagation.BaseStationSession) endpointPage {
	return func(ctx context.Context, afterID int64, limit int) (models.EndpointPage, error) {
		missed, err := s.changedSince(ctx, station.Reach, pkgendpoint.EndpointStatusDetached, station.DisconnectedAt, afterID, limit)
		if err != nil {
			return models.EndpointPage{}, fmt.Errorf(errFmtFetchDetachedEndpoints, station.ID, err)
		}
		return missed, nil
	}
}

// byStatus reads a page of the endpoints in reach with the status.
func (s *propagationService) byStatus(ctx context.Context, reach propagation.Reach, status string, afterID int64, limit int) (models.EndpointPage, error) {
	if tenantID, ownOnly := reach.OwnTenant(); ownOnly {
		return s.endpointRepo.ListTenantByStatus(ctx, tenantID, status, afterID, limit)
	}
	return s.endpointRepo.ListByStatus(ctx, status, afterID, limit)
}

// changedSince reads a page of the endpoints in reach whose status was
// changed to, or restated as, status after since.
func (s *propagationService) changedSince(ctx context.Context, reach propagation.Reach, status string, since *time.Time, afterID int64, limit int) (models.EndpointPage, error) {
	if tenantID, ownOnly := reach.OwnTenant(); ownOnly {
		return s.endpointRepo.ListTenantAttachmentChangedSince(ctx, tenantID, status, since, afterID, limit)
	}
	return s.endpointRepo.ListAttachmentChangedSince(ctx, status, since, afterID, limit)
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
