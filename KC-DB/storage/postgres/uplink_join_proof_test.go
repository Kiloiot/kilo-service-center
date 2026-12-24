package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const joinAttachCnt = uint32(77)

// completesJoin opens the next session of the endpoint and marks the join completed, as the real completion does.
type completesJoin struct {
	calls      int
	err        error
	definition *models.DefinitionSnapshot
}

func (c *completesJoin) CompleteReserved(ctx context.Context, tx *sqlx.Tx, tenantID, endpointID int64, definition *models.DefinitionSnapshot) (*models.CompletedJoin, error) {
	c.calls++
	c.definition = definition
	if c.err != nil {
		return nil, c.err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE endpoints SET session_number = session_number + 1 WHERE tenant_id = $1 AND id = $2`, tenantID, endpointID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE pending_joins SET status = 'completed', session_key = NULL, ended_at = now() WHERE endpoint_id = $1 AND status = 'reserved'`, endpointID); err != nil {
		return nil, err
	}
	return &models.CompletedJoin{AttachCnt: joinAttachCnt}, nil
}

func (f *transmissionFixture) reserveJoin(t *testing.T) int64 {
	t.Helper()
	var id int64
	require.NoError(t, f.db.Get(&id, `INSERT INTO pending_joins (tenant_id, endpoint_id, setup_number, attach_cnt, basestation_session_id, operation_id, session_key, attach_record, reserved_at)
		VALUES ($1, $2, 1, $3, $4, 1, '\x01', '{}', now()) RETURNING id`, transmissionTenant, f.endpointID, joinAttachCnt, f.sessions[0]))
	return id
}

func (f *transmissionFixture) provingCopy(joinID int64, number uint32) *models.UplinkCopy {
	received := f.copyFrom(0, 1, number, "aa")
	received.Check = models.CheckValidSignature
	received.Key.SessionNumber = 1
	received.ProvenJoinID = &joinID
	return received
}

func (f *transmissionFixture) endpointSession(t *testing.T) int64 {
	var n int64
	require.NoError(t, f.db.Get(&n, `SELECT session_number FROM endpoints WHERE id = $1`, f.endpointID))
	return n
}

func completesWhenReserved(in *models.SettlementInput) *models.SettlementPlan {
	plan := &models.SettlementPlan{Status: models.TransmissionSettled, WinnerID: in.Candidates[0].ID, HasValues: true, ValidSignature: true, SignatureChecked: true,
		Uses: []models.CounterUse{{Kind: models.PacketCounterNetwork, Counter: uint32(in.Transmission.PacketCnt)}}}
	if id := in.Candidates[0].ProvenJoinID; id != nil && in.Joins[*id] == models.JoinReserved {
		plan.CompletesJoinID = *id
	}
	return plan
}

func TestAReadingThatProvesAJoinCompletesItBeforeItIsStored(t *testing.T) {
	f := newTransmissionFixture(t)
	completion := &completesJoin{}
	f.store.UseJoinCompletion(completion)
	joinID := f.reserveJoin(t)
	_, err := f.store.Arrive(testutil.TestContext(), f.provingCopy(joinID, 12), nil)
	require.NoError(t, err)
	f.clock.Advance(500e6)

	settled, err := f.store.SettleNext(testutil.TestContext(), decides(completesWhenReserved), nil)

	require.NoError(t, err)
	require.NotNil(t, settled)
	require.NotNil(t, settled.JoinCompleted)
	assert.Equal(t, joinAttachCnt, settled.JoinCompleted.AttachCnt)
	assert.Equal(t, 1, completion.calls)
	assert.EqualValues(t, 1, f.endpointSession(t), "the endpoint is in the session the join opened")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM pending_joins WHERE status = 'completed'`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE session_number = 1 AND status = 'settled'`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM used_packet_counters WHERE session_number = 1`), "the number is counted in the session the join opened")
	assert.Zero(t, f.count(t, `SELECT count(*) FROM used_packet_counters WHERE session_number = 0`))
}

func TestAJoinThatEndedBeforeTheDecisionIsNotCompletedAgain(t *testing.T) {
	for name, status := range map[string]models.JoinStatus{"completed": models.JoinCompleted, "cancelled": models.JoinCancelled, "replaced": models.JoinReplaced} {
		t.Run(name, func(t *testing.T) {
			f := newTransmissionFixture(t)
			completion := &completesJoin{}
			f.store.UseJoinCompletion(completion)
			joinID := f.reserveJoin(t)
			_, err := f.store.Arrive(testutil.TestContext(), f.provingCopy(joinID, 12), nil)
			require.NoError(t, err)
			_, err = f.db.Exec(`UPDATE pending_joins SET status = $1, session_key = NULL, ended_at = now() WHERE id = $2`, string(status), joinID)
			require.NoError(t, err)
			var seen models.JoinStatus
			f.clock.Advance(500e6)

			_, err = f.store.SettleNext(testutil.TestContext(), decides(func(in *models.SettlementInput) *models.SettlementPlan {
				seen = in.Joins[joinID]
				return completesWhenReserved(in)
			}), nil)

			require.NoError(t, err)
			assert.Equal(t, status, seen, "the decision sees where the join stands")
			assert.Zero(t, completion.calls)
		})
	}
}

func TestAFailedCompletionLeavesTheReadingUndecided(t *testing.T) {
	f := newTransmissionFixture(t)
	completion := &completesJoin{err: errors.New("completion refused")}
	f.store.UseJoinCompletion(completion)
	joinID := f.reserveJoin(t)
	_, err := f.store.Arrive(testutil.TestContext(), f.provingCopy(joinID, 12), nil)
	require.NoError(t, err)
	f.clock.Advance(500e6)

	_, err = f.store.SettleNext(testutil.TestContext(), decides(completesWhenReserved), nil)

	require.Error(t, err)
	assert.Zero(t, f.endpointSession(t))
	assert.Zero(t, f.count(t, `SELECT count(*) FROM messages`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM pending_joins WHERE status = 'reserved'`), "the join stays reserved")
}

func TestARejectedProvingReadingLeavesTheJoinReserved(t *testing.T) {
	f := newTransmissionFixture(t)
	completion := &completesJoin{}
	f.store.UseJoinCompletion(completion)
	joinID := f.reserveJoin(t)
	_, err := f.store.Arrive(testutil.TestContext(), f.provingCopy(joinID, 12), nil)
	require.NoError(t, err)
	f.clock.Advance(500e6)

	_, err = f.store.SettleNext(testutil.TestContext(), decides(rejectsEverything), nil)

	require.NoError(t, err)
	assert.Zero(t, completion.calls)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM pending_joins WHERE status = 'reserved'`))
}

func TestACandidateKeepsTheJoinItProvesOnlyWhileTheJoinExists(t *testing.T) {
	f := newTransmissionFixture(t)
	joinID := f.reserveJoin(t)
	_, err := f.store.Arrive(testutil.TestContext(), f.provingCopy(joinID, 12), nil)
	require.NoError(t, err)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_candidates WHERE proven_join_id IS NOT NULL`))

	_, err = f.db.Exec(`DELETE FROM pending_joins WHERE id = $1`, joinID)

	require.NoError(t, err)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_candidates WHERE proven_join_id IS NULL`))
}
