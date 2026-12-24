package postgres

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

// confirm is the station's confirmation of the reserved join: under the endpoint lock it completes the join when it still stands.
func (f *transmissionFixture) confirm(t *testing.T) bool {
	t.Helper()
	tx, err := f.db.Beginx()
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.Exec(`SELECT 1 FROM endpoints WHERE id = $1 FOR UPDATE`, f.endpointID)
	require.NoError(t, err)
	done, err := tx.Exec(`UPDATE pending_joins SET status = 'completed', session_key = NULL, ended_at = now() WHERE endpoint_id = $1 AND status = 'reserved'`, f.endpointID)
	require.NoError(t, err)
	changed, err := done.RowsAffected()
	require.NoError(t, err)
	if changed > 0 {
		_, err = tx.Exec(`UPDATE endpoints SET session_number = session_number + 1 WHERE id = $1`, f.endpointID)
		require.NoError(t, err)
	}
	require.NoError(t, tx.Commit())
	return changed > 0
}

func (f *transmissionFixture) arriveProving(t *testing.T, joinID int64) {
	t.Helper()
	_, err := f.store.Arrive(testutil.TestContext(), f.provingCopy(joinID, 12), nil)
	require.NoError(t, err)
	f.clock.Advance(500e6)
}

func TestTheConfirmationFirstThenTheProvingReadingGivesOneSessionAndOneReading(t *testing.T) {
	f := newTransmissionFixture(t)
	completion := &completesJoin{}
	f.store.UseJoinCompletion(completion)
	joinID := f.reserveJoin(t)
	f.arriveProving(t, joinID)

	require.True(t, f.confirm(t))
	settled, err := f.store.SettleNext(testutil.TestContext(), decides(completesWhenReserved), nil)

	require.NoError(t, err)
	require.NotNil(t, settled)
	assert.Nil(t, settled.JoinCompleted, "the join was completed by the confirmation")
	assert.Zero(t, completion.calls)
	assert.EqualValues(t, 1, f.endpointSession(t))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM used_packet_counters WHERE session_number = 1`))
}

func TestTheConfirmationAndTheProvingReadingAtTheSameMomentGiveOneSessionAndOneReading(t *testing.T) {
	f := newTransmissionFixture(t)
	completion := &completesJoin{}
	f.store.UseJoinCompletion(completion)
	joinID := f.reserveJoin(t)
	f.arriveProving(t, joinID)
	start := make(chan struct{})
	var confirmed bool
	var group sync.WaitGroup
	group.Add(2)
	go func() {
		defer group.Done()
		<-start
		confirmed = f.confirm(t)
	}()
	go func() {
		defer group.Done()
		<-start
		_, err := f.store.SettleNext(testutil.TestContext(), decides(completesWhenReserved), nil)
		assert.NoError(t, err)
	}()
	close(start)
	group.Wait()

	assert.EqualValues(t, 1, f.endpointSession(t), "one session number was taken")
	assert.Equal(t, 1, completion.calls+boolCount(confirmed), "one completion in all")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM pending_joins WHERE status = 'completed'`))
}

func boolCount(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestASecondStationHearingTheProvingTransmissionAddsAReceptionNotAReading(t *testing.T) {
	f := newTransmissionFixture(t)
	completion := &completesJoin{}
	f.store.UseJoinCompletion(completion)
	joinID := f.reserveJoin(t)
	second := f.provingCopy(joinID, 12)
	second.StationSessionID = f.sessions[1]
	second.Message.BsEui = f.stations[1]
	second.Message.OpId = 2
	_, err := f.store.Arrive(testutil.TestContext(), f.provingCopy(joinID, 12), nil)
	require.NoError(t, err)
	_, err = f.store.Arrive(testutil.TestContext(), second, nil)
	require.NoError(t, err)
	f.clock.Advance(500e6)

	settled, err := f.store.SettleNext(testutil.TestContext(), decides(completesWhenReserved), nil)

	require.NoError(t, err)
	require.NotNil(t, settled)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions`))
	assert.Equal(t, 2, f.count(t, `SELECT count(*) FROM uplink_candidates`), "two receptions of one transmission")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages`))
	assert.Equal(t, 1, completion.calls)
	assert.EqualValues(t, 1, f.endpointSession(t))
}

func TestANewWorkerOnTheSameRowsSettlesAProvingTransmissionAfterARestart(t *testing.T) {
	f := newTransmissionFixture(t)
	f.store.UseJoinCompletion(&completesJoin{})
	joinID := f.reserveJoin(t)
	f.arriveProving(t, joinID)
	completion := &completesJoin{}
	restarted := NewUplinkTransmissionStore(f.db, f.clock, f.store.log, models.ArrivalOrder{})
	restarted.UseJoinCompletion(completion)

	settled, err := restarted.SettleNext(testutil.TestContext(), decides(completesWhenReserved), nil)

	require.NoError(t, err)
	require.NotNil(t, settled)
	require.NotNil(t, settled.JoinCompleted)
	assert.Equal(t, 1, completion.calls)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages`))
	assert.EqualValues(t, 1, f.endpointSession(t))
}
