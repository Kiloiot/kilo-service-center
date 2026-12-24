package builders

import (
	"context"
	"errors"
	"fmt"

	"github.com/jmoiron/sqlx"

	bssciservices "github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/bssci"
	blueprintresolver "github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/bssci/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/adapters"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/postgres"
)

// newJoinedReadingChecker builds the decoder that checks a copy under the keys a reserved join will leave.
func newJoinedReadingChecker(infra *Infrastructure) (*blueprintresolver.DecoderService, error) {
	keys, err := bssciservices.NewJoinedKeySource(infra.Repos.Endpoints, infra.Repos.ApplicationKeys)
	if err != nil {
		return nil, err
	}
	counters := blueprintresolver.NewReadingCounters()
	return blueprintresolver.NewDecoderService(infra.LoggerIface, blueprintresolver.ApplicationLayer{
		Keys:     keys,
		Counters: counters,
		Heard:    counters,
	})
}

var errJoinNoLongerReserved = errors.New("the reserved join ended before the reading completed it")

// settlementJoins completes the reserved join a decided reading proves, inside the decision's transaction.
type settlementJoins struct {
	db    *postgres.DB
	joins bssciservices.JoinProof
}

func (s settlementJoins) CompleteReserved(ctx context.Context, tx *sqlx.Tx, tenantID, endpointID int64, definition *models.DefinitionSnapshot) (*models.CompletedJoin, error) {
	ops := adapters.EndpointSessionOpsIn(s.db.ResumeTransaction(tx))
	held, err := ops.ReservedJoin(ctx, tenantID, endpointID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errJoinNoLongerReserved, err)
	}
	done, err := s.joins.CompleteReserved(ctx, ops, tenantID, endpointID, bssciservices.SnapshotKeyUse(definition))
	if err != nil {
		return nil, err
	}
	if !done {
		return nil, errJoinNoLongerReserved
	}
	return &models.CompletedJoin{AttachCnt: held.AttachCnt, BaseStationSessionID: held.BaseStationSessionID}, nil
}
