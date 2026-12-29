package bssciservices

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

type storedAnswer struct{ answer *models.StationAnswer }

func (s storedAnswer) AnswerFor(context.Context, int64, int64) (*models.StationAnswer, error) {
	return s.answer, nil
}

func TestRoutedUplinkIngest_ARetryGetsItsStoredAnswerBeforeOwnerOrDeviceIsLookedUp(t *testing.T) {
	readingID := uuid.New()
	router := &RoutedUplinkIngest{answers: storedAnswer{&models.StationAnswer{ReadingID: readingID}}}

	result, err := router.Ingest(testutil.TestContext(), &bssci.UplinkPayload{OpID: 4},
		bssci.UplinkIngestOptions{Source: bssci.UplinkSourceBSSCI, StationSessionID: 3})

	require.NoError(t, err)
	assert.Equal(t, readingID.String(), result.MessageID)
	assert.True(t, result.IsDuplicate)
}

type recordingPipeline struct {
	calls   int
	station uint64
}

func (r *recordingPipeline) ingest(payload *bssci.UplinkPayload, _ bssci.UplinkIngestOptions, _ *UplinkOwner, _ *models.EndPoint) (*bssci.IngestResult, error) {
	r.calls++
	r.station = payload.BsEUI
	return &bssci.IngestResult{}, nil
}

type foundOwner struct{}

func (foundOwner) ResolveOwner(context.Context, models.EUI) (bssci.EndpointOwner, error) {
	return bssci.EndpointOwner{TenantID: 7}, nil
}

type foundEndpoint struct{ rules models.RulesStatus }

func (f foundEndpoint) Get(context.Context, models.EUI) (*models.EndPoint, error) {
	return &models.EndPoint{ID: 1, RulesStatus: f.rules}, nil
}

func (f foundEndpoint) GetByEUI(context.Context, int64, []byte) (*models.EndPoint, error) {
	return f.Get(testutil.TestContext(), models.EUI{})
}

func TestRoutedUplinkIngest_ARelayedUplinkFollowsTheRulesOfItsEndpoint(t *testing.T) {
	const synthetic = uint64(0x70B3D59CD0009999)
	for _, rules := range []models.RulesStatus{models.RulesPrevious, models.RulesDraining, models.RulesActive} {
		t.Run(string(rules), func(t *testing.T) {
			owners, err := NewUplinkOwnerResolver(nil, foundOwner{}, nil, &mockLoggerForDispatch{}, 7)
			require.NoError(t, err)
			previous, active := &recordingPipeline{}, &recordingPipeline{}
			router := &RoutedUplinkIngest{
				owners: owners, endpoints: foundEndpoint{rules}, answers: storedAnswer{nil},
				previous:  &UplinkIngestServiceImpl{syntheticFederationBsEUI: synthetic},
				pipelines: models.ByRules[ownedUplinkPipeline]{Previous: previous, Active: active},
			}

			_, err = router.Ingest(testutil.TestContext(), &bssci.UplinkPayload{EpEUI: 1, BsEUI: 5}, bssci.UplinkIngestOptions{Source: bssci.UplinkSourceFederation})

			require.NoError(t, err)
			chosen, other := previous, active
			if rules == models.RulesActive {
				chosen, other = active, previous
			}
			assert.Equal(t, 1, chosen.calls)
			assert.Zero(t, other.calls)
			assert.Equal(t, synthetic, chosen.station, "a relayed reception carries the synthetic station number")
		})
	}
}
