package bssci

import (
	"context"
	"strconv"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	dbconfig "github.com/Kiloiot/kilo-service-center/KC-DB/common/config"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

// relocateHeldDownlinks moves the owner's downlinks for the endpoint that a
// station other than its serving one holds: each is revoked at its holder by
// a relocation dlDataRev (BSSCI §5.13) and, once the holder gives it up, sent
// to the serving station. A holder that is not connected keeps its downlinks,
// as does every holder while the serving station cannot take them, and a
// downlink the holder is already asked to drop is not moved.
func (s *Server) relocateHeldDownlinks(ctx context.Context, ownerTenantID int64, epEUI uint64) {
	serving, err := s.servingSession(ctx, ownerTenantID, epEUI)
	if err != nil {
		return
	}
	s.relocateHeldAwayFrom(ctx, ownerTenantID, epEUI, serving.BaseStationEUI)
}

// noServingStation is the station no held command is excluded for: every holder is asked.
const noServingStation = uint64(0)

// TakeBackHeldCommands asks every connected station that holds a command of the endpoint to give it up. A
// command given up waits again and is not reported to its sender as revoked; the answer of a station that
// had already sent it settles it as sent. A holder that is not connected keeps its commands, and is named.
func (s *Server) TakeBackHeldCommands(ctx context.Context, ownerTenantID int64, epEUI uint64) {
	s.relocateHeldAwayFrom(ctx, ownerTenantID, epEUI, noServingStation)
}

// relocateHeldAwayFrom sends each holder other than keep the relocation dlDataRev of the commands it holds.
func (s *Server) relocateHeldAwayFrom(ctx context.Context, ownerTenantID int64, epEUI, keep uint64) {
	held, err := s.pendingDownlinks.ListHeldElsewhere(ctx, ownerTenantID, epEUI, keep)
	if err != nil {
		s.logger.WarnContext(ctx, LogBSSCIRelocationListFailed, logger.FieldEpEui, epEUI, logger.FieldError, err)
		return
	}
	for _, downlink := range held {
		holder := s.sessions.byEUI(downlink.BsEUI, func(session *Session) bool { return session.HandshakeComplete })
		if holder == nil {
			s.logger.WarnContext(ctx, LogBSSCIHeldCommandHolderOffline,
				logger.FieldQueID, downlink.QueID, logger.FieldEpEui, epEUI, logger.FieldBsEui, downlink.BsEUI)
			continue
		}
		s.relocateHeldDownlink(ctx, holder, ownerTenantID, epEUI, downlink)
	}
}

// relocateHeldDownlink sends the holder the relocation dlDataRev of one
// downlink while no other dlDataRev for it is being sent or awaits an answer.
func (s *Server) relocateHeldDownlink(ctx context.Context, holder *Session, ownerTenantID int64, epEUI uint64, downlink storage.HeldDownlink) {
	queID := int64(downlink.QueID) //nolint:gosec // ListHeldElsewhere returns stored, signed-range queue ids
	if !holder.revokeClaims.claim(queID) {
		return
	}
	defer holder.revokeClaims.release(queID)
	if s.revokeInFlight(holder, queID) != nil || !s.claimRelocation(downlink.QueID, holder.ID) {
		return
	}
	if err := s.sendDLDataRevoke(holder.ID, epEUI, downlink.QueID, ownerTenantID, true); err != nil {
		s.relocations.Delete(downlink.QueID)
		s.logger.WarnContext(ctx, LogBSSCIRelocationRevokeFailed,
			logger.FieldQueID, downlink.QueID, logger.FieldBsEui, downlink.BsEUI, logger.FieldError, err)
	}
}

// claimRelocation records a relocation of queID at the holding session; it is
// refused while one is in flight at a session that is still connected.
func (s *Server) claimRelocation(queID uint64, sessionID string) bool {
	previous, loaded := s.relocations.LoadOrStore(queID, sessionID)
	if !loaded {
		return true
	}
	if holder, ok := previous.(string); ok {
		if _, live := s.sessions.get(holder); live {
			return false
		}
	}
	return s.relocations.CompareAndSwap(queID, previous, sessionID)
}

// completeRelocation answers the holder's dlDataRevRsp to a relocation: the
// holder no longer has the downlink, so it returns to pending, the operation
// is completed with dlDataRevCmp, and the downlink is sent to the serving
// station at once, or waits for the endpoint's next downlink window when that
// station cannot take it. Nothing is recorded as revoked. A downlink that
// cannot be returned to pending is answered with error and stays recorded at
// the holder, whose not-held answer to the next relocation returns it.
// handled is false when an owner turned the relocation into a revocation
// first: the answer then ends the downlink.
func (s *Server) completeRelocation(session *Session, opID, queueID int64) (handled bool, err error) {
	session.revokeClaims.acquire(queueID)
	target := s.revokeOperationOf(session, opID)
	if !target.relocation {
		session.revokeClaims.release(queueID)
		return false, nil
	}
	s.endRelocation(queueID)
	owner, released, refusal := s.reclaimRelocated(session, target)
	if refusal != nil {
		s.removeOperationRecord(session, opID)
		err = s.sendErrorReplacingOperation(session, opID, refusal.Posix, ResolveErrorMessage(refusal.Token))
	} else if err = s.sendMessage(session, map[string]interface{}{"command": mioty.CmdDLDataRevokeComplete, "opId": opID}); err == nil {
		s.removeOperationRecord(session, opID)
	}
	session.revokeClaims.release(queueID)
	if err != nil {
		return true, err
	}
	s.dispatchRelocated(owner, released)
	return true, nil
}

// refuseRelocation settles the holder's error answer to a relocation
// dlDataRev (BSSCI §5.17). A code that says the holder does not hold the
// downlink gives it up as a dlDataRevRsp would, and it returns to pending;
// any other leaves it where it is, as the station may already have sent it,
// for its dlDataRes to settle. handled is false when an owner turned the
// relocation into a revocation first.
func (s *Server) refuseRelocation(ctx context.Context, session *Session, opID, queueID int64, code int) (handled bool) {
	session.revokeClaims.acquire(queueID)
	target := s.revokeOperationOf(session, opID)
	if !target.relocation {
		session.revokeClaims.release(queueID)
		return false
	}
	s.endRelocation(queueID)
	var owner int64
	var released []storage.PendingDownlink
	var refusal *CatalogError
	if s.config.revokeNotHeld(code) {
		owner, released, refusal = s.reclaimRelocated(session, target)
	}
	if !s.config.revokeNotHeld(code) || refusal != nil {
		s.logger.InfoContext(ctx, LogBSSCIRelocationRefused,
			logger.FieldQueID, queueID, logger.FieldBsEui, session.BaseStationEUI, logger.FieldCode, code)
	}
	s.removeOperationRecord(session, opID)
	session.revokeClaims.release(queueID)
	s.dispatchRelocated(owner, released)
	return true
}

// reclaimRelocated returns to pending the downlink the holder gave up on a
// relocation dlDataRev, under the owner tenant its record names; the error
// is the one the holder's answer is refused with.
func (s *Server) reclaimRelocated(session *Session, target revokeOperation) (int64, []storage.PendingDownlink, *CatalogError) {
	owner, err := strconv.ParseInt(target.tenant, 10, 64)
	if err != nil {
		s.logger.WarnContext(s.sessionContext(session), LogBSSCIRelocationOwnerUnparsable,
			logger.FieldQueID, target.queueID, logger.FieldError, err)
		return 0, nil, NewCatalogError(ErrInvalidTenantIDFormat, POSIX_EINVAL)
	}
	ctx, cancel := context.WithTimeout(pkgcontext.WithTenantID(s.safeCtx(), owner), dbconfig.DefaultQueryTimeout)
	defer cancel()
	released, err := s.downlinkReclaimer.ReclaimRelocated(ctx, owner, target.queueID, session.BaseStationEUI)
	if err != nil {
		s.logger.ErrorContext(ctx, LogBSSCIRelocationReleaseFailed,
			logger.FieldQueID, target.queueID, logger.FieldBsEui, session.BaseStationEUI, logger.FieldError, err)
		return owner, nil, NewCatalogError(errDatabaseError, POSIX_EIO)
	}
	return owner, released, nil
}

// dispatchRelocated sends each downlink a holder gave up to the station now
// serving its endpoint, or leaves it pending for the endpoint's next window.
func (s *Server) dispatchRelocated(owner int64, released []storage.PendingDownlink) {
	ctx := pkgcontext.WithTenantID(s.safeCtx(), owner)
	for _, downlink := range released {
		serving, err := s.servingSession(ctx, owner, downlink.EpEUI)
		if err != nil {
			continue
		}
		s.dispatchAheadOfWindow(ctx, serving, downlink)
	}
}

// endRelocation forgets the relocation of a recorded queue id; a queue id
// below zero was never claimed.
func (s *Server) endRelocation(queueID int64) {
	if queueID < 0 {
		return
	}
	s.relocations.Delete(uint64(queueID))
}
