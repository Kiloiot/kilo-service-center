package bssci

import (
	"context"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// OpenPropagation is an attach or detach propagate sent on a session that no
// answer has completed yet: the decision it carries and the endpoint's setup
// and session it was made for.
type OpenPropagation struct {
	Decision      models.AttachmentDecision
	EUI           uint64
	EndpointID    int64
	DecidedAt     *time.Time
	SetupNumber   int64
	SessionNumber int64
}

// Carries reports whether the propagate carries exactly the decision the endpoint holds now.
func (o OpenPropagation) Carries(decision models.AttachmentDecision, endpoint *models.EndPoint) bool {
	return o.Decision == decision && o.EndpointID == endpoint.ID && models.StationAttachment{
		DecidedAt: o.DecidedAt, SetupNumber: o.SetupNumber, SessionNumber: o.SessionNumber,
	}.SameDecisionAs(endpoint)
}

// OpenPropagations lists the propagates in flight on the session, read from
// the same records a resumed session reissues from.
func (s *Server) OpenPropagations(ctx context.Context, sessionID string) ([]OpenPropagation, error) {
	session, exists := s.sessions.get(sessionID)
	if !exists {
		return nil, nil
	}
	operations, err := s.pendingOps.load(ctx, session)
	if err != nil {
		return nil, err
	}
	var open []OpenPropagation
	for _, op := range operations {
		decision, isPropagate := propagateDecisions[op.OperationType]
		if !isPropagate {
			continue
		}
		record, ok := propagateRecordOf(op.Metadata)
		if !ok {
			continue
		}
		open = append(open, OpenPropagation{
			Decision: decision, EUI: record.EUI, EndpointID: record.ID, DecidedAt: record.DecidedAt,
			SetupNumber: record.SetupNumber, SessionNumber: record.SessionNumber,
		})
	}
	return open, nil
}

var propagateDecisions = map[string]models.AttachmentDecision{
	mioty.CmdAttachPropagate: models.DecisionAttached,
	mioty.CmdDetachPropagate: models.DecisionDetached,
}
