package bssci

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"strconv"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/scheduler"
	dbconfig "github.com/Kiloiot/kilo-service-center/KC-DB/common/config"
	"github.com/Kiloiot/kilo-service-center/KC-DB/common/validation"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

// RevokeDownlink implements DownlinkScheduler.RevokeDownlink to cancel a queued downlink
// message before delivery (SCACI §3.11 DL Data Revoke).
//
// A downlink still pending in the queue is held by no base station, so it is
// revoked in the queue alone and bsEui is zero. A downlink a base station
// holds (reserved or queued) is revoked there with dlDataRev (BSSCI §3.13);
// the row becomes revoked when the base station confirms. A reference that
// names an organization or endpoint reaches only that owner's downlink. A
// downlink that left the station it was read at before its revoke was sent,
// as a finished relocation returns it to the queue, is looked up once more.
//
// Returns:
//   - bsEui: EUI of base station asked to revoke; zero when revoked in the queue
//   - error: scheduler.ErrSchedulerQueueNotFound if entry doesn't exist or already
//     finished, scheduler.ErrSchedulerResourceMissing if the holding BS is disconnected
func (s *Server) RevokeDownlink(ctx context.Context, ref scheduler.DownlinkRef) (bsEui uint64, err error) {
	// Bound the caller's context and carry the tenant for query scoping.
	ctx, cancel := context.WithTimeout(pkgcontext.WithTenantID(ctx, ref.TenantID), dbconfig.DefaultQueryTimeout)
	defer cancel()

	if ref.QueID > math.MaxInt64 {
		return 0, scheduler.ErrSchedulerQueueNotFound
	}
	revocation := storage.DownlinkRevocation{
		QueID:          int64(ref.QueID),
		TenantID:       ref.TenantID,
		OrganizationID: ref.OrganizationID,
		EpEUI:          ref.EpEUI,
	}
	bsEui, err = s.revokeWhereHeld(ctx, revocation)
	if errors.Is(err, errDownlinkMoved) {
		bsEui, err = s.revokeWhereHeld(ctx, revocation)
	}
	return bsEui, err
}

// errDownlinkMoved reports a downlink that left its holding station, as a
// finished relocation returns it to the queue, before its revoke was sent.
var errDownlinkMoved = errors.New(ResolveErrorMessage(errDownlinkMovedDuringRevoke))

// revokeWhereHeld revokes the downlink in the queue while it is pending, else
// at the base station holding it.
func (s *Server) revokeWhereHeld(ctx context.Context, revocation storage.DownlinkRevocation) (uint64, error) {
	revoked, err := s.downlinkRevoke.RevokeDownlink(ctx, revocation)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", ResolveErrorMessage(errDatabaseError), err)
	}
	if revoked {
		s.recordQueueRevoked(ctx, revocation)
		return 0, nil
	}
	return s.revokeAtBaseStation(ctx, revocation)
}

// recordQueueRevoked files the downlink a revoke ended in the queue under its
// owner; the revoke stands when the event cannot be recorded.
func (s *Server) recordQueueRevoked(ctx context.Context, revocation storage.DownlinkRevocation) {
	downlink, err := s.downlinkQueueStore.GetDownlinkByRevocation(ctx, revocation)
	if err == nil {
		err = s.auditLogger.RecordQueueRevoked(ctx, downlink)
	}
	if err != nil {
		s.logger.ErrorContext(ctx, LogBSSCIFailedToRecordDLDataRevokedEvent,
			logger.FieldQueID, revocation.QueID,
			logger.FieldTenantID, revocation.TenantID,
			logger.FieldError, err)
	}
}

// revokeAtBaseStation sends dlDataRev to the base station holding the
// downlink; a downlink that has already finished cannot be revoked.
func (s *Server) revokeAtBaseStation(ctx context.Context, revocation storage.DownlinkRevocation) (uint64, error) {
	downlink, err := s.downlinkQueueStore.GetDownlinkByRevocation(ctx, revocation)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, storage.ErrNotFound) {
		return 0, scheduler.ErrSchedulerQueueNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("%s: %w", ResolveErrorMessage(errDatabaseError), err)
	}
	if downlink.Status.Terminal() {
		return 0, scheduler.ErrSchedulerQueueNotFound
	}

	stillHeld := func() (bool, error) {
		current, err := s.downlinkQueueStore.GetDownlinkByRevocation(ctx, revocation)
		if err != nil {
			return false, fmt.Errorf("%s: %w", ResolveErrorMessage(errDatabaseError), err)
		}
		return current.BsEui == downlink.BsEui && current.Status != mioty.DLQueueStatusPending && !current.Status.Terminal(), nil
	}
	return downlink.BsEui, s.revokeAtHolder(downlink, revocation.TenantID, stillHeld)
}

// RevokeHeldDownlink asks the base station holding a downlink whose lifetime
// ended to drop it (BSSCI §3.13); the downlink stays revoking until the
// station answers or reports a result for it.
//
// Returns:
//   - error: scheduler.ErrSchedulerResourceMissing if the holding base station
//     is disconnected, or the send failure
func (s *Server) RevokeHeldDownlink(_ context.Context, downlink *storage.DownlinkMessage) error {
	ownerTenantID, err := strconv.ParseInt(downlink.TenantID, 10, 64)
	if err != nil {
		return fmt.Errorf("%s: %w", ResolveErrorMessage(ErrInvalidTenantIDFormat), err)
	}
	return s.revokeAtHolder(downlink, ownerTenantID, nil)
}

// revokeAtHolder sends dlDataRev for the owner tenant's downlink to the base
// station holding it, unless a dlDataRev for it is already in flight on that
// station's session, whose answer settles it. A relocation in flight becomes
// the revocation, so its answer ends the downlink instead of moving it.
// stillHeld, when given, confirms the station still holds the downlink once
// no answer can move it any more; errDownlinkMoved reports it does not.
func (s *Server) revokeAtHolder(downlink *storage.DownlinkMessage, ownerTenantID int64, stillHeld func() (bool, error)) error {
	epEUI, err := validation.ParseEUI(downlink.EPEUI)
	if err != nil {
		return fmt.Errorf("%s", ResolveErrorMessage(errInvalidEndpointEUIFormat))
	}
	queID, ok := downlink.WireQueueID()
	if !ok {
		return fmt.Errorf("%s", ResolveErrorMessage(errInvalidQueueID))
	}
	session := s.sessions.byEUI(downlink.BsEui, nil)
	if session == nil {
		return scheduler.ErrSchedulerResourceMissing
	}
	session.revokeClaims.acquire(downlink.QueID)
	defer session.revokeClaims.release(downlink.QueID)
	if inFlight := s.revokeInFlight(session, downlink.QueID); inFlight != nil {
		if relocating, _ := inFlight.Metadata[metadataKeyRelocation].(bool); relocating {
			return s.turnRelocationIntoRevocation(session, inFlight, ownerTenantID, epEUI, queID)
		}
		s.logRevokeInFlight(session, downlink.QueID)
		return nil
	}
	if stillHeld != nil {
		held, err := stillHeld()
		if err != nil {
			return err
		}
		if !held {
			return errDownlinkMoved
		}
	}
	if err := s.SendDLDataRevoke(session.ID, epEUI, queID, ownerTenantID); err != nil {
		return fmt.Errorf("%s: %w", ResolveErrorMessage(errFailedToSendDlDataRev), err)
	}
	return nil
}

// revokeInFlight returns the session's dlDataRev operation for the queue id,
// or nil when none awaits the station's answer.
func (s *Server) revokeInFlight(session *Session, queID int64) *PendingOperation {
	for _, op := range s.statusSvc.SessionOperations(s.sessionContext(session), session) {
		if op.OperationType != mioty.CmdDLDataRevoke || op.Metadata == nil {
			continue
		}
		if recorded, err := coerceInt64(op.Metadata[models.EventDetailKeyQueID]); err == nil && recorded == queID {
			return op
		}
	}
	return nil
}

// turnRelocationIntoRevocation rewrites the recovery record of a relocation
// dlDataRev the station has not answered as a revocation, persisted so a
// resumed session keeps it, and files the revoke under the owner as a sent
// revocation would be. The station's answer then ends the downlink.
func (s *Server) turnRelocationIntoRevocation(session *Session, relocation *PendingOperation, ownerTenantID int64, epEUI, queID uint64) error {
	metadata := maps.Clone(relocation.Metadata)
	delete(metadata, metadataKeyRelocation)
	revocation := *relocation
	revocation.Metadata = metadata
	ctx := s.sessionContext(session)
	if err := s.statusSvc.RecordPendingOperation(ctx, session, relocation.OperationID, &revocation, session.DbSessionID); err != nil {
		return fmt.Errorf("%s: %w", ResolveErrorMessage(errFailedToPersistPendingOperation), err)
	}
	s.relocations.Delete(queID)
	s.logger.InfoContext(ctx, LogBSSCIRelocationTurnedIntoRevocation,
		logger.FieldQueID, queID, logger.FieldBsEui, session.BaseStationEUI, logger.FieldOpID, relocation.OperationID)
	s.recordRevokeInitiated(session, ownerTenantID, epEUI, queID, relocation.OperationID)
	return nil
}

// logRevokeInFlight logs a dlDataRev not sent because one for the queue id is
// already on its way to the station or awaits its answer.
func (s *Server) logRevokeInFlight(session *Session, queID int64) {
	s.logger.DebugContext(s.sessionContext(session), LogBSSCIRevokeAlreadyInFlight,
		logger.FieldQueID, queID, logger.FieldBsEui, session.BaseStationEUI)
}

// askAgainToDrop asks the connected station again to drop each overdue
// downlink it holds (BSSCI §3.13); one whose dlDataRev the resumed session
// reissued is not asked twice. A station unreachable when the downlink's
// lifetime ended was never asked, and a KC-Core restart left the question
// open. A station whose session is not resumed holds none any more.
func (s *Server) askAgainToDrop(ctx context.Context, session *Session) {
	revoking, err := s.downlinkQueueStore.ListStationRevocations(ctx, session.BaseStationEUI)
	if err != nil {
		s.logger.ErrorContext(ctx, LogBSSCIFailedToListStationRevocations,
			logger.FieldBsEui, session.BaseStationEUI, logger.FieldError, err)
		return
	}
	for _, downlink := range revoking {
		if err := s.RevokeHeldDownlink(ctx, downlink); err != nil {
			s.logger.WarnContext(ctx, LogBSSCIFailedToResendRevocation,
				logger.FieldQueID, downlink.QueID, logger.FieldBsEui, session.BaseStationEUI, logger.FieldError, err)
		}
	}
}
