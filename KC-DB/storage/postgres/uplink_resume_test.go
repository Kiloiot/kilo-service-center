package postgres

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

func TestALostAnswerIsGivenAgainBeforeAndAfterTheDecisionAndTheReadingStaysOne(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	first, err := f.store.Arrive(ctx, f.copyFrom(0, 7, 12, "aa"), nil)
	require.NoError(t, err)

	beforeDecision, err := f.store.Arrive(ctx, f.copyFrom(0, 7, 12, "aa"), nil)
	require.NoError(t, err)
	f.settleAfterDeadline(t, f.store, firstCandidate{})
	afterDecision, err := f.store.Arrive(ctx, f.copyFrom(0, 7, 12, "aa"), nil)
	require.NoError(t, err)

	for name, again := range map[string]*models.ArrivalResult{"before": beforeDecision, "after": afterDecision} {
		assert.Equal(t, models.ArrivalRetry, again.Kind, name)
		assert.Equal(t, first.ReadingID, again.ReadingID, name)
	}
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_candidates`))
}

func TestACopyCheckedWithAnEditedDefinitionIsToBeCheckedAgainWithThePinnedOne(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	pinned := &models.DefinitionSnapshot{Blueprint: json.RawMessage(`{"version":1}`), Calibration: json.RawMessage(`{"offset":1}`)}
	edited := &models.DefinitionSnapshot{Blueprint: json.RawMessage(`{"version":2}`), Calibration: json.RawMessage(`{"offset":2}`)}
	_, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "aa"), pinned)
	require.NoError(t, err)

	recheck, err := f.store.Arrive(ctx, f.copyFrom(1, 1, 12, "aa"), edited)
	require.NoError(t, err)
	joined, err := f.store.Arrive(ctx, f.copyFrom(1, 1, 12, "aa"), recheck.Pinned)

	require.NoError(t, err)
	assert.Equal(t, models.ArrivalRecheck, recheck.Kind)
	require.NotNil(t, recheck.Pinned)
	assert.JSONEq(t, `{"version":1}`, string(recheck.Pinned.Blueprint))
	assert.Equal(t, models.ArrivalJoined, joined.Kind)
	assert.Equal(t, 2, f.count(t, `SELECT count(*) FROM uplink_candidates`), "the rejected attempt stored nothing")
	assert.Zero(t, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE definition_snapshot = '{"version":2}'::jsonb`))
}

func TestACopyCheckedWithTheSameDefinitionIsStoredWithoutARecheck(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	pinned := &models.DefinitionSnapshot{Blueprint: json.RawMessage(`{"a":1,"b":2}`), Calibration: json.RawMessage(`{}`)}
	_, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "aa"), pinned)
	require.NoError(t, err)
	reordered := &models.DefinitionSnapshot{Blueprint: json.RawMessage(`{"b":2,"a":1}`), Calibration: json.RawMessage(`{}`)}

	joined, err := f.store.Arrive(ctx, f.copyFrom(1, 1, 12, "aa"), reordered)

	require.NoError(t, err)
	assert.Equal(t, models.ArrivalJoined, joined.Kind)
}
