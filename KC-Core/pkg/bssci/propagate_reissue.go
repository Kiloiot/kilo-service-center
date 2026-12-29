package bssci

import (
	"context"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

// supersededOnResume replaces a stored operation that no longer stands with an error (BSSCI §5.17) instead of
// sending it again: the operation ends on both sides. Whether it stands, and what is done about the station that
// may already hold it, is the operation type's own rule in the command table. It reports whether the operation
// was replaced.
func (s *Server) supersededOnResume(ctx context.Context, session *Session, op *PendingOperation) (bool, error) {
	stands, known := s.commands.stands(op.OperationType)
	if !known {
		return false, nil
	}
	current, err := stands(s, ctx, session, op)
	if err != nil {
		return false, fmt.Errorf(errFmtCheckStoredOperation, op.OperationID, err)
	}
	if current {
		return false, nil
	}
	s.logger.InfoContext(ctx, LogBSSCIResumedOperationSuperseded,
		logger.FieldOpID, op.OperationID,
		logger.FieldType, op.OperationType)
	if supersede, found := s.commands.supersede(op.OperationType); found {
		supersede(s, ctx, session, op)
	}
	if err := s.sendErrorReplacingOperation(session, op.OperationID, POSIX_EPROTO, ResolveErrorMessage(errOperationSuperseded)); err != nil {
		return false, fmt.Errorf(errFmtReissuePendingOperationAfterResume, op.OperationID, err)
	}
	return true, nil
}

// propagateStands says whether a stored propagate still stands, by the check a first send makes; a record that
// cannot be read is sent as it is.
func propagateStands(check func(s *Server, ctx context.Context, record PropagatedEndpoint) (bool, error)) func(*Server, context.Context, *Session, *PendingOperation) (bool, error) {
	return func(s *Server, ctx context.Context, _ *Session, op *PendingOperation) (bool, error) {
		record, ok := propagateRecordOf(op.Metadata)
		if !ok {
			return true, nil
		}
		return check(s, pkgcontext.WithTenantID(ctx, record.TenantID), record)
	}
}

func (s *Server) attachmentStands(ctx context.Context, record PropagatedEndpoint) (bool, error) {
	return s.propagatedAttachments.AttachmentStands(ctx, record.TenantID, record.ID, record.DecidedAt)
}

func (s *Server) detachmentStands(ctx context.Context, record PropagatedEndpoint) (bool, error) {
	return s.propagatedAttachments.DetachmentStands(ctx, record.EUI, record.DecidedAt)
}

// holdAttachUntilDetached notes that the station may already have taken a stored attach that no longer stands,
// so a detach or the current attach follows.
func (s *Server) holdAttachUntilDetached(ctx context.Context, session *Session, op *PendingOperation) {
	if record, ok := propagateRecordOf(op.Metadata); ok {
		s.holdUntilDetached(pkgcontext.WithTenantID(ctx, record.TenantID), session, record)
	}
}
