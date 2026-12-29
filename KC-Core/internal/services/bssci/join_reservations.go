package bssciservices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
)

// JoinTx is the transaction-scoped operation set of a join: the attach writes and the reservation.
type JoinTx interface {
	EndpointSessionTx
	ForwardKeyTx
	ReserveJoin(ctx context.Context, in models.JoinReservation) (*models.PendingJoin, error)
	ReservedJoin(ctx context.Context, tenantID, endpointID int64) (*models.PendingJoin, error)
	JoinHeldBy(ctx context.Context, tenantID, endpointID, baseStationSessionID, operationID int64) (*models.PendingJoin, error)
	CompleteJoin(ctx context.Context, join *models.PendingJoin) error
	JoinConfirmationTx
}

// JoinConfirmationTx records, inside the join's transaction, that the station which carried the join holds
// the endpoint's new session.
type JoinConfirmationTx interface {
	RestateEndpointStatus(ctx context.Context, tenantID, endpointID int64, status string) (bool, error)
	ConfirmStationAttachment(ctx context.Context, c models.StationConfirmation) (bool, error)
}

// JoinTransactionRunner runs one join operation inside a transaction.
type JoinTransactionRunner interface {
	Run(ctx context.Context, fn func(JoinTx) error) error
}

// JoinProof lets a reading that arrives before the station's confirmation prove the join it follows.
type JoinProof interface {
	// ReservedJoin is the endpoint's reserved join; nil when none is reserved.
	ReservedJoin(ctx context.Context, tenantID, endpointID int64) (*models.PendingJoin, error)
	// KeyUse reads the keys the endpoint's definition needs; call it before opening the transaction and pass
	// the value to CompleteReserved. A definition that cannot be read is logged and reads as unknown.
	KeyUse(ctx context.Context, tenantID, endpointID int64) blueprint.KeyUse
	// CompleteReserved writes the endpoint's reserved join inside tx, which the caller opened and
	// which holds no other lock; false when no join is reserved any more.
	CompleteReserved(ctx context.Context, tx JoinTx, tenantID, endpointID int64, use blueprint.KeyUse) (bool, error)
}

// JoinReservationStore holds the joins of endpoints on the new rules until a station confirms them, and proves them.
type JoinReservationStore struct {
	tx JoinTransactionRunner
	attachWriter
	chain forwardKeyChain
	uses  KeyUseReader
}

// NewJoinReservations creates the reservations over the same attach writes the previous rules use.
func NewJoinReservations(tx JoinTransactionRunner, stations PrimaryStationLookup, uses KeyUseReader, clk clock.Clock, log logger.Logger) (*JoinReservationStore, error) {
	if tx == nil {
		return nil, errNilAttachTransactionRunner
	}
	writer, err := newAttachWriter(stations, clk, log)
	if err != nil {
		return nil, err
	}
	if uses == nil {
		return nil, errNilKeyUseReader
	}
	return &JoinReservationStore{tx: tx, attachWriter: writer, uses: uses}, nil
}

// ReserveJoin makes the join the endpoint's reservation; the endpoint itself is not touched.
func (j *JoinReservationStore) ReserveJoin(ctx context.Context, join bssci.JoinReservation) error {
	rec := join.Record
	return j.tx.Run(ctx, func(tx JoinTx) error {
		stored, err := tx.LockAttachCounter(ctx, rec.TenantID, rec.EndpointID)
		if err != nil {
			return fmt.Errorf("%s: %w", bssci.LogBSSCIFailedToLockAttachCounter, err)
		}
		if !bssci.AttachCounterAdvances(stored, int64(rec.AttachCnt)) {
			return bssci.ErrAttachCounterStale
		}
		attachRecord, err := json.Marshal(rec)
		if err != nil {
			return fmt.Errorf("%w: %w", errEncodeJoinRecord, err)
		}
		_, err = tx.ReserveJoin(ctx, models.JoinReservation{
			TenantID: rec.TenantID, EndpointID: rec.EndpointID, AttachCnt: rec.AttachCnt,
			BaseStationSessionID: join.BaseStationSessionID, OperationID: join.OperationID,
			SessionKey: rec.EncryptedKey, AttachRecord: attachRecord,
		})
		if errors.Is(err, storage.ErrJoinInProgress) {
			return bssci.ErrJoinInProgress
		}
		return err
	})
}

// CompleteJoin writes the confirmed join in one transaction: the endpoint, its session, the session number
// and the end of the reservation. An ended reservation writes nothing.
func (j *JoinReservationStore) CompleteJoin(ctx context.Context, completion bssci.JoinCompletion) (bool, error) {
	completed := false
	use := j.KeyUse(ctx, completion.TenantID, completion.EndpointID)
	err := j.tx.Run(ctx, func(tx JoinTx) error {
		if _, err := tx.LockAttachCounter(ctx, completion.TenantID, completion.EndpointID); err != nil {
			return fmt.Errorf("%s: %w", bssci.LogBSSCIFailedToLockAttachCounter, err)
		}
		held, err := tx.JoinHeldBy(ctx, completion.TenantID, completion.EndpointID, completion.BaseStationSessionID, completion.OperationID)
		if errors.Is(err, storage.ErrJoinNotCurrent) {
			return nil
		}
		if err != nil {
			return err
		}
		completed, err = j.write(ctx, tx, held, use)
		return err
	})
	if err != nil {
		return false, txLifecycleError(err, bssci.LogBSSCIFailedToBeginTransaction, bssci.LogBSSCIFailedToCommitAttachTransaction)
	}
	return completed, nil
}

// KeyUse reads the keys the endpoint's definition needs; an unreadable definition erases nothing.
func (j *JoinReservationStore) KeyUse(ctx context.Context, tenantID, endpointID int64) blueprint.KeyUse {
	use, err := j.uses.KeyUseOfEndpoint(ctx, tenantID, endpointID)
	if err != nil {
		j.logger.WarnContext(ctx, logJoinKeyUseUnreadable, logger.FieldEndpointID, endpointID, logger.FieldError, err)
		return blueprint.KeyUse{}
	}
	return use
}

// ReservedJoin reads the endpoint's reserved join without changing anything; nil when none is reserved.
func (j *JoinReservationStore) ReservedJoin(ctx context.Context, tenantID, endpointID int64) (*models.PendingJoin, error) {
	var held *models.PendingJoin
	err := j.tx.Run(ctx, func(tx JoinTx) error {
		found, err := tx.ReservedJoin(ctx, tenantID, endpointID)
		if errors.Is(err, storage.ErrNotFound) {
			return nil
		}
		held = found
		return err
	})
	return held, err
}

// CompleteReserved completes the endpoint's reserved join in the caller's transaction.
func (j *JoinReservationStore) CompleteReserved(ctx context.Context, tx JoinTx, tenantID, endpointID int64, use blueprint.KeyUse) (bool, error) {
	if _, err := tx.LockAttachCounter(ctx, tenantID, endpointID); err != nil {
		return false, fmt.Errorf("%s: %w", bssci.LogBSSCIFailedToLockAttachCounter, err)
	}
	held, err := tx.ReservedJoin(ctx, tenantID, endpointID)
	if errors.Is(err, storage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return j.write(ctx, tx, held, use)
}

// write applies the reserved join to the endpoint and ends the reservation; false when another setup of the endpoint
// has replaced the one the join was reserved for.
func (j *JoinReservationStore) write(ctx context.Context, tx JoinTx, held *models.PendingJoin, use blueprint.KeyUse) (bool, error) {
	var rec bssci.AttachSessionRecord
	if err := json.Unmarshal(held.AttachRecord, &rec); err != nil {
		return false, fmt.Errorf("%w: %w", errDecodeJoinRecord, err)
	}
	rec.EncryptedKey = held.SessionKey
	former, err := tx.GetEndpoint(ctx, rec.EndpointID, rec.TenantID)
	if err != nil {
		return false, fmt.Errorf("%w: %w", errLoadEndpointProvisioning, err)
	}
	if former.SetupNumber != held.SetupNumber {
		return false, nil
	}
	if err := j.persistAttach(ctx, tx, rec); err != nil {
		return false, err
	}
	if err := j.chain.advance(ctx, tx, former, use); err != nil {
		return false, err
	}
	if err := tx.CompleteJoin(ctx, held); err != nil {
		return false, err
	}
	return true, confirmCarrier(ctx, tx, held)
}

// confirmCarrier records the attachment the join made and that the station which carried the join holds it:
// that station answered the join, so it has the new session, and no propagate is ever sent to it.
func confirmCarrier(ctx context.Context, tx JoinTx, held *models.PendingJoin) error {
	if _, err := tx.RestateEndpointStatus(ctx, held.TenantID, held.EndpointID, bssci.EndpointStatusAttached); err != nil {
		return fmt.Errorf("%w: %w", errRecordAttachment, err)
	}
	joined, err := tx.GetEndpoint(ctx, held.EndpointID, held.TenantID)
	if err != nil {
		return fmt.Errorf("%w: %w", errLoadEndpointProvisioning, err)
	}
	_, err = tx.ConfirmStationAttachment(ctx, models.StationConfirmation{
		BaseStationSessionID: held.BaseStationSessionID, TenantID: held.TenantID, EndpointID: held.EndpointID,
		Decision: models.DecisionAttached, DecidedAt: joined.AttachmentChangedAt,
		SetupNumber: joined.SetupNumber, SessionNumber: joined.SessionNumber,
	})
	if err != nil {
		return fmt.Errorf("%w: %w", errConfirmCarrier, err)
	}
	return nil
}

var (
	_ bssci.JoinReservations = (*JoinReservationStore)(nil)
	_ JoinProof              = (*JoinReservationStore)(nil)
)
