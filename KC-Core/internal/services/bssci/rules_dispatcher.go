package bssciservices

import (
	"context"

	"github.com/google/uuid"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// EndpointRules tells which rules an endpoint follows.
type EndpointRules interface {
	RulesStatus(ctx context.Context, tenantID int64, epEUI []byte) (models.RulesStatus, error)
}

// DownlinkHolds marks the commands of an endpoint as waiting for a visible reason.
type DownlinkHolds interface {
	Hold(ctx context.Context, tenantID int64, epEUI []byte, reason models.HoldReason) error
	Release(ctx context.Context, tenantID int64, epEUI []byte, reason models.HoldReason) error
}

// rulesDispatcher hands each endpoint's commands to the dispatcher of the rules it follows. A draining endpoint
// sends nothing and its waiting commands say why.
type rulesDispatcher struct {
	logger  logger.Logger
	byRules models.ByRules[bssci.DownlinkDispatcher]
	rules   EndpointRules
	holds   DownlinkHolds
}

// NewRulesDispatcher builds the dispatcher that follows the rules of each endpoint.
func NewRulesDispatcher(
	log logger.Logger, byRules models.ByRules[bssci.DownlinkDispatcher], rules EndpointRules, holds DownlinkHolds,
) (bssci.DownlinkDispatcher, error) {
	switch {
	case log == nil:
		return nil, ErrNilDispatcherLogger
	case byRules.Previous == nil || byRules.Active == nil:
		return nil, ErrNilDispatcherByRules
	case rules == nil:
		return nil, ErrNilRulesLookup
	case holds == nil:
		return nil, ErrNilDownlinkHolds
	}
	return &rulesDispatcher{logger: log, byRules: byRules, rules: rules, holds: holds}, nil
}

// DispatchIfAvailable follows the rules of the endpoint the telegram came from.
func (d *rulesDispatcher) DispatchIfAvailable(
	ctx context.Context, ownerTenantID int64, session *bssci.Session, epEUI uint64, messageID string, responseExp bool,
) (bool, error) {
	dispatcher, err := d.dispatcherFor(ctx, ownerTenantID, epEUI)
	if dispatcher == nil || err != nil {
		return false, err
	}
	return dispatcher.DispatchIfAvailable(ctx, ownerTenantID, session, epEUI, messageID, responseExp)
}

// DispatchQueue follows the rules of the endpoint the command is for.
func (d *rulesDispatcher) DispatchQueue(
	ctx context.Context, ownerTenantID int64, enqueueOrgUUID uuid.UUID, session *bssci.Session, queueID, epEUI uint64,
) (bool, error) {
	dispatcher, err := d.dispatcherFor(ctx, ownerTenantID, epEUI)
	if dispatcher == nil || err != nil {
		return false, err
	}
	return dispatcher.DispatchQueue(ctx, ownerTenantID, enqueueOrgUUID, session, queueID, epEUI)
}

// dispatcherFor returns nil, with no error, for a draining endpoint after marking its commands as waiting.
func (d *rulesDispatcher) dispatcherFor(ctx context.Context, tenantID int64, epEUI uint64) (bssci.DownlinkDispatcher, error) {
	euiBytes := mioty.EUI64Bytes(epEUI)
	status, err := d.rules.RulesStatus(ctx, tenantID, euiBytes)
	if err != nil {
		d.logger.ErrorContext(ctx, LogRulesLookupFailed, logger.FieldEpEui, epEUI, logger.FieldError, err)
		return nil, err
	}
	if status.HoldsDownlinks() {
		if err := d.holds.Hold(ctx, tenantID, euiBytes, models.HoldDraining); err != nil {
			d.logger.ErrorContext(ctx, LogDrainingHoldFailed, logger.FieldEpEui, epEUI, logger.FieldError, err)
		}
		return nil, nil
	}
	if err := d.holds.Release(ctx, tenantID, euiBytes, models.HoldDraining); err != nil {
		d.logger.ErrorContext(ctx, LogDrainingHoldFailed, logger.FieldEpEui, epEUI, logger.FieldError, err)
	}
	return d.byRules.For(status), nil
}
