package bssci

import (
	"context"
	"strconv"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

// relocateHeldDownlinks moves the owner's downlinks for the endpoint that a
// station other than its serving one holds: each is revoked at its holder by
// a relocation dlDataRev (BSSCI §3.13) and, once the holder gives it up, sent
// to the serving station. A holder that is not connected keeps its downlinks,
// as does every holder while the serving station cannot take them.
func (s *Server) relocateHeldDownlinks(ctx context.Context, ownerTenantID int64, epEUI uint64) {
	serving, err := s.servingSession(ctx, ownerTenantID, epEUI)
	if err != nil {
		return
	}
	held, err := s.pendingDownlinks.ListHeldElsewhere(ctx, ownerTenantID, epEUI, serving.BaseStationEUI)
	if err != nil {
		s.logger.WarnContext(ctx, LogBSSCIRelocationListFailed, logger.FieldEpEui, epEUI, logger.FieldError, err)
		return
	}
	for _, downlink := range held {
		holder := s.sessions.byEUI(downlink.BsEUI, func(session *Session) bool { return session.HandshakeComplete })
		if holder == nil || !s.claimRelocation(downlink.QueID, holder.ID) {
			continue
		}
		if err := s.sendDLDataRevoke(holder.ID, epEUI, downlink.QueID, ownerTenantID, true); err != nil {
			s.relocations.Delete(downlink.QueID)
			s.logger.WarnContext(ctx, LogBSSCIRelocationRevokeFailed,
				logger.FieldQueID, downlink.QueID, logger.FieldBsEui, downlink.BsEUI, logger.FieldError, err)
		}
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
// station cannot take it. Nothing is recorded as revoked.
func (s *Server) completeRelocation(session *Session, opID int64, target revokeOperation) error {
	defer s.endRelocation(target.queueID)
	ownerTenantID, err := strconv.ParseInt(target.tenant, 10, 64)
	if err != nil {
		s.logger.WarnContext(s.sessionContext(session), LogBSSCIRelocationOwnerUnparsable,
			logger.FieldQueID, target.queueID, logger.FieldError, err)
	}
	ctx := pkgcontext.WithTenantID(s.safeCtx(), ownerTenantID)
	var released []storage.PendingDownlink
	if err == nil {
		released, err = s.downlinkReclaimer.ReclaimRelocated(ctx, ownerTenantID, target.queueID, session.BaseStationEUI)
		if err != nil {
			s.logger.ErrorContext(ctx, LogBSSCIRelocationReleaseFailed,
				logger.FieldQueID, target.queueID, logger.FieldBsEui, session.BaseStationEUI, logger.FieldError, err)
		}
	}
	if err := s.sendMessage(session, map[string]interface{}{"command": mioty.CmdDLDataRevokeComplete, "opId": opID}); err != nil {
		return err
	}
	s.removeOperationRecord(session, opID)
	for _, downlink := range released {
		serving, err := s.servingSession(ctx, ownerTenantID, downlink.EpEUI)
		if err != nil {
			continue
		}
		s.dispatchAheadOfWindow(ctx, serving, downlink)
	}
	return nil
}

// endRelocation forgets the relocation of a recorded queue id; a queue id
// below zero was never claimed.
func (s *Server) endRelocation(queueID int64) {
	if queueID < 0 {
		return
	}
	s.relocations.Delete(uint64(queueID))
}

// abandonRelocation leaves a downlink where it is when its holder answers the
// relocation dlDataRev with error (BSSCI §3.17): the station may already have
// transmitted it, so its dlDataRes settles it.
func (s *Server) abandonRelocation(ctx context.Context, session *Session, target revokeOperation, code int) {
	s.endRelocation(target.queueID)
	s.logger.InfoContext(ctx, LogBSSCIRelocationRefused,
		logger.FieldQueID, target.queueID, logger.FieldBsEui, session.BaseStationEUI, logger.FieldCode, code)
}
