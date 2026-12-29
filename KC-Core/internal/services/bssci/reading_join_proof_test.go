package bssciservices

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	bpdecoder "github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/bssci/blueprint"
	pkgblueprint "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

type reservedJoinOf struct{ join *models.PendingJoin }

func (r reservedJoinOf) ReservedJoin(context.Context, int64, int64) (*models.PendingJoin, error) {
	return r.join, nil
}

// validOnlyUnderAJoin verifies a copy only when the check runs under a join proof, as the joined keys do.
type validOnlyUnderAJoin struct{ checks int }

func (v *validOnlyUnderAJoin) Check(ctx context.Context, _ *models.Blueprint, _ []byte, _ uint8, _ map[string]interface{}, _ *pkgblueprint.Uplink) (*bpdecoder.ReadingCheck, error) {
	v.checks++
	if _, err := joinProofOf(ctx); err != nil {
		return &bpdecoder.ReadingCheck{Status: models.CheckInvalidSignature}, nil
	}
	return &bpdecoder.ReadingCheck{Status: models.CheckValidSignature}, nil
}

func provingFixture(t *testing.T, join *models.PendingJoin, check models.CheckStatus) (*ReadingCollector, *validOnlyUnderAJoin, checkRun, *models.EndPoint, *models.UplinkCopy) {
	t.Helper()
	checker := &validOnlyUnderAJoin{}
	collector := NewReadingCollector(&arrivalCounter{}, checker, definitionsOfVersion{typeEUI: 1}, nil, logger.NewNop())
	collector.WithJoinProof(reservedJoinOf{join: join}, checker)
	record, err := json.Marshal(bssci.AttachSessionRecord{AttachCnt: 5})
	require.NoError(t, err)
	if join != nil {
		join.AttachRecord = record
	}
	endpoint := &models.EndPoint{ID: 7, TenantID: 3, SessionNumber: 4}
	received := &models.UplinkCopy{Check: check, Message: &mioty.ULDataMessage{}, Key: models.TransmissionKey{TenantID: 3, EndpointID: 7, SessionNumber: 4}}
	run := checkRun{definition: &models.Blueprint{}, payload: &bssci.UplinkPayload{UserData: []byte{1}}, key: received.Key}
	return collector, checker, run, endpoint, received
}

func TestProveJoin_ACopyThatVerifiesOnlyUnderTheReservedJoinBelongsToTheNextSession(t *testing.T) {
	collector, _, run, endpoint, received := provingFixture(t, &models.PendingJoin{ID: 91}, models.CheckInvalidSignature)

	require.NoError(t, collector.proveJoin(testutil.TestContext(), run, endpoint, received))

	require.NotNil(t, received.ProvenJoinID)
	assert.EqualValues(t, 91, *received.ProvenJoinID)
	assert.EqualValues(t, 5, received.Key.SessionNumber, "the reading is keyed to the session the join opens, one above the present")
	assert.Equal(t, models.CheckValidSignature, received.Check)
}

func TestProveJoin_NothingIsChangedWithoutAReservedJoinOrForACopyThatAlreadyVerifies(t *testing.T) {
	for name, tc := range map[string]struct {
		join  *models.PendingJoin
		check models.CheckStatus
	}{
		"no join reserved":          {nil, models.CheckInvalidSignature},
		"received already verifies": {&models.PendingJoin{ID: 91}, models.CheckValidSignature},
		"received is unsigned":      {&models.PendingJoin{ID: 91}, models.CheckUnsigned},
	} {
		t.Run(name, func(t *testing.T) {
			collector, checker, run, endpoint, received := provingFixture(t, tc.join, tc.check)

			require.NoError(t, collector.proveJoin(testutil.TestContext(), run, endpoint, received))

			assert.Nil(t, received.ProvenJoinID)
			assert.EqualValues(t, 4, received.Key.SessionNumber)
			assert.Equal(t, tc.check, received.Check)
			assert.Zero(t, checker.checks)
		})
	}
}
