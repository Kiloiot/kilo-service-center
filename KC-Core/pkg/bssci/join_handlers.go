package bssci

import (
	"context"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// endpointJoinsOverTheAir reports whether an attach by the endpoint is admitted: on the new rules an endpoint
// that sends only or holds a permanent key never joins; on the previous ones a pre-attached endpoint joins
// through a station of its owner.
func endpointJoinsOverTheAir(endpoint *models.EndPoint, ownStation bool) bool {
	if endpoint.RulesStatus.New() {
		return endpoint.Bidi && !endpoint.PreAttach
	}
	return !endpoint.PreAttach || ownStation
}

// answerJoin records the join before the station is answered: on the new rules as a reservation
// that changes nothing for the endpoint yet, on the previous ones as the attachment itself.
func (s *Server) answerJoin(ctx context.Context, rules models.RulesStatus, rec AttachSessionRecord, stationSessionID, operationID int64) error {
	if rules.New() {
		return s.joins.ReserveJoin(ctx, JoinReservation{Record: rec, BaseStationSessionID: stationSessionID, OperationID: operationID})
	}
	return s.attachPersistence.PersistAttachSession(ctx, rec)
}

// completeJoin writes the join a station confirmed; on the previous rules it was written when
// the station was answered. It reports whether the join stands, so an ended one is not announced, and the
// station session whose confirmation the join recorded, which is zero on the previous rules.
func (s *Server) completeJoin(ctx context.Context, recovery map[string]interface{}, completion JoinCompletion) (standing bool, carriedBy int64, err error) {
	rules, _ := recovery[metadataKeyJoinRules].(string)
	if !models.RulesStatus(rules).New() {
		return true, noCarrier, nil
	}
	completed, err := s.joins.CompleteJoin(ctx, completion)
	if err != nil {
		return false, noCarrier, err
	}
	if !completed {
		s.logger.InfoContext(s.safeCtx(), LogBSSCIJoinNoLongerStands, logger.FieldOpID, completion.OperationID)
		return false, noCarrier, nil
	}
	return true, completion.BaseStationSessionID, nil
}

// noCarrier is the carrier of a join that recorded no station's confirmation.
const noCarrier = int64(0)
