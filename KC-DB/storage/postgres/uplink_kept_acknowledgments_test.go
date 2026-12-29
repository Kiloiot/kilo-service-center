package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

func TestTheSweepMatchesAnAcknowledgmentWhoseResultWasStoredWithoutAMatch(t *testing.T) {
	f := newTransmissionFixture(t)
	f.decideAcknowledging(t, 12)
	f.seedTransmittedCommand(t, 710, 11)

	first, err := f.store.MatchKeptAcknowledgments(testutil.TestContext(), models.KeptAcknowledgmentBatch)
	require.NoError(t, err)
	second, err := f.store.MatchKeptAcknowledgments(testutil.TestContext(), models.KeptAcknowledgmentBatch)
	require.NoError(t, err)

	assert.Equal(t, 1, first)
	assert.Zero(t, second, "a second sweep finds nothing left")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM message_delivery_outbox WHERE acknowledged_downlink_id IS NOT NULL`), "one acknowledgment per channel")
	assert.Zero(t, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE ack_channels IS NOT NULL`))
}

func TestTheSweepLeavesAnAcknowledgmentWaitingWhileItsCommandIsNotTransmitted(t *testing.T) {
	f := newTransmissionFixture(t)
	f.decideAcknowledging(t, 12)

	matched, err := f.store.MatchKeptAcknowledgments(testutil.TestContext(), models.KeptAcknowledgmentBatch)

	require.NoError(t, err)
	assert.Zero(t, matched)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE ack_channels IS NOT NULL`))
}

// A command sent before the present session answers another reading, so it must not take a place in the batch.
func TestTheSweepPassesOverACommandSentBeforeThePresentSession(t *testing.T) {
	f := newTransmissionFixture(t)
	f.decideAcknowledging(t, 12)
	f.seedTransmittedCommand(t, 712, 11)
	listed := func() (rows []struct {
		TenantID int64  `db:"tenant_id"`
		EpEUI    []byte `db:"ep_eui"`
		Window   int64  `db:"window"`
	}) {
		require.NoError(t, f.db.Select(&rows, sqlOpenKeptAcknowledgments, models.KeptAcknowledgmentBatch))
		return rows
	}
	require.Len(t, listed(), 1)

	_, err := f.db.Exec(`UPDATE uplink_transmissions SET session_number = 1`)
	require.NoError(t, err)
	_, err = f.db.Exec(`UPDATE endpoints SET session_number = 1 WHERE id = $1`, f.endpointID)
	require.NoError(t, err)
	require.Len(t, listed(), 1, "without a stored session there is no bound")
	f.startSessionAfterEveryCommand(t)

	assert.Empty(t, listed())
}

func (f *transmissionFixture) startSessionAfterEveryCommand(t *testing.T) {
	t.Helper()
	_, err := f.db.Exec(`UPDATE downlink_queue SET transmitted_at = NOW() - INTERVAL '1 hour'`)
	require.NoError(t, err)
	_, err = f.db.Exec(`INSERT INTO endpoint_sessions (endpoint_id, tenant_id, session_id, attach_cnt, status)
		SELECT id, tenant_id, gen_random_uuid(), 1, 'active' FROM endpoints WHERE id = $1`, f.endpointID)
	require.NoError(t, err)
}

func TestTheSweepMatchesAtMostTheBatch(t *testing.T) {
	f := newTransmissionFixture(t)
	f.decideAcknowledging(t, 12)
	f.seedTransmittedCommand(t, 711, 11)

	matched, err := f.store.MatchKeptAcknowledgments(testutil.TestContext(), 0)

	require.NoError(t, err)
	assert.Zero(t, matched)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE ack_channels IS NOT NULL`))
}

func TestAKeptAcknowledgmentThatCanNeverMatchEndsInsteadOfBeingReadAgain(t *testing.T) {
	cases := map[string]func(f *transmissionFixture, t *testing.T){
		"the endpoint left the session": func(f *transmissionFixture, t *testing.T) {
			_, err := f.db.Exec(`UPDATE endpoints SET session_number = session_number + 1 WHERE id = $1`, f.endpointID)
			require.NoError(t, err)
		},
		"the retention passed": func(f *transmissionFixture, _ *testing.T) {
			f.clock.Advance(models.KeptAcknowledgmentRetention + time.Minute)
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := newTransmissionFixture(t)
			f.decideAcknowledging(t, 12)
			change(f, t)

			matched, err := f.store.MatchKeptAcknowledgments(testutil.TestContext(), models.KeptAcknowledgmentBatch)

			require.NoError(t, err)
			assert.Zero(t, matched)
			assert.Zero(t, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE ack_channels IS NOT NULL`))
			assert.Zero(t, f.count(t, `SELECT count(*) FROM message_delivery_outbox WHERE acknowledged_downlink_id IS NOT NULL`))
		})
	}
}
