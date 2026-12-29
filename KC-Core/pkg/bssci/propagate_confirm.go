package bssci

import (
	"context"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// synchronizeAgainWhileStateUnknown asks for one more synchronization on the
// next status tick after an answer of a resumed station whose held state is
// not known yet: the run that finds nothing left to send makes it known.
func (s *Server) synchronizeAgainWhileStateUnknown(ctx context.Context, session *Session) {
	if !session.IsResumed || session.retry.stateKnown() {
		return
	}
	known, err := s.propagatedAttachments.StationStateKnown(ctx, session.DbSessionID)
	if err != nil {
		s.logger.WarnContext(ctx, LogBSSCIFailedToConfirmStationAttachment,
			logger.FieldSessionID, session.DbSessionID,
			logger.FieldError, err)
		return
	}
	if known {
		session.retry.markStateKnown()
		return
	}
	session.retry.askForRun()
}

// holdUntilDetached notes that the station took an attach that no longer
// stands, so it may hold the key, and asks for it to be synchronized on the
// next status tick: the work function then detaches or replaces the attachment.
func (s *Server) holdUntilDetached(ctx context.Context, session *Session, record PropagatedEndpoint) {
	if superseded, err := s.attachedByLaterDecision(ctx, record); err == nil && superseded {
		session.retry.askForRun()
		return
	}
	err := s.propagatedAttachments.RecordStationMayHold(ctx, models.StationMayHold{
		BaseStationSessionID: session.DbSessionID, EUI: storedEUI(record.EUI), TenantID: record.TenantID, EndpointID: record.ID,
		DecidedAt: record.DecidedAt, SetupNumber: record.SetupNumber, SessionNumber: record.SessionNumber,
	})
	if err != nil {
		s.logger.WarnContext(ctx, LogBSSCIFailedToRecordStationMayHold,
			logger.FieldEpEui, record.EUI,
			logger.FieldSessionID, session.DbSessionID,
			logger.FieldError, err)
		s.propagateFailed(session)
		return
	}
	session.retry.askForRun()
}

// attachedByLaterDecision says whether the endpoint was attached again after the decision a record carries: the
// attach that follows replaces what the station took, so nothing is left to detach.
func (s *Server) attachedByLaterDecision(ctx context.Context, record PropagatedEndpoint) (bool, error) {
	stands, err := s.propagatedAttachments.DetachmentStands(ctx, record.EUI, record.DecidedAt)
	return !stands, err
}

// forgetRemovedEndpoint drops the record of an endpoint removed while the
// station held it, once the station answered its detach.
func (s *Server) forgetRemovedEndpoint(ctx context.Context, session *Session, record PropagatedEndpoint) {
	if err := s.propagatedAttachments.ForgetRemovedEndpoint(ctx, session.DbSessionID, storedEUI(record.EUI)); err != nil {
		s.logger.WarnContext(ctx, LogBSSCIFailedToConfirmStationAttachment,
			logger.FieldEpEui, record.EUI,
			logger.FieldSessionID, session.DbSessionID,
			logger.FieldError, err)
	}
}

// confirmStationDecision records the answer of the session's station for the
// decision a propagate carried and reports whether the answer is new and for
// the decision that stands. Whatever the station answered for an outdated
// decision confirms nothing: the standing decision is still sent to it.
func (s *Server) confirmStationDecision(ctx context.Context, session *Session, record PropagatedEndpoint, decision models.AttachmentDecision) bool {
	recorded, err := s.propagatedAttachments.ConfirmStationAttachment(ctx, models.StationConfirmation{
		BaseStationSessionID: session.DbSessionID, TenantID: record.TenantID, EndpointID: record.ID, Decision: decision,
		DecidedAt: record.DecidedAt, SetupNumber: record.SetupNumber, SessionNumber: record.SessionNumber,
	})
	if err != nil {
		s.logger.WarnContext(ctx, LogBSSCIFailedToConfirmStationAttachment,
			logger.FieldEpEui, record.EUI,
			logger.FieldSessionID, session.DbSessionID,
			logger.FieldError, err)
		s.propagateFailed(session)
		return false
	}
	return recorded
}
