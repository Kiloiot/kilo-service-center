package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	attemptBurned  = models.AttemptStatus("burned")
	attemptSettled = models.AttemptStatus("settled")
)

// editWaitProbe is how long a waiting lock is observed before the edit is committed.
const editWaitProbe = 300 * time.Millisecond

var guardFingerprint = make([]byte, 32)

type guardedAttempt struct {
	f       *activationFixture
	repo    *DownlinkAttemptRepository
	attempt *models.DownlinkAttempt
	queID   int64
	// session is the station session that confirmed the endpoint.
	session int64
}

// newGuardedAttempt prepares an attempt for an endpoint on the new rules, sealed under a key whose source is at revision 1.
func newGuardedAttempt(t *testing.T) *guardedAttempt {
	t.Helper()
	f := newActivationFixture(t)
	stored := f.stored(t)
	f.endpoint.ID = stored.ID
	ctx := testutil.TestContext()
	_, err := f.db.ExecContext(ctx, `UPDATE endpoints SET rules_status = 'active' WHERE id = $1`, stored.ID)
	require.NoError(t, err)
	_, err = f.db.ExecContext(ctx, `INSERT INTO command_sources (endpoint_id, tenant_id, key_fingerprint, source_type, revision)
		VALUES ($1, $2, $3, 'kilocenter', 1)`, stored.ID, activationTestTenant, guardFingerprint)
	require.NoError(t, err)
	queID := queueCommand(t, f)
	reservations := &DownlinkReservations{db: f.db, clock: clock.SystemClock{}}
	dl, err := reservations.LockNextPendingDownlink(ctx, activationTestTenant, f.endpoint.EUI[:])
	require.NoError(t, err)
	require.NoError(t, reservations.ReserveLockedDownlink(ctx, dl, activationTestTenant, testStationEUI))
	revision, counter, kind := int64(1), int64(1), models.PacketCounterNetwork
	attempt := &models.DownlinkAttempt{
		TenantID: activationTestTenant, DownlinkID: dl.ID, EndpointID: stored.ID, SetupNumber: stored.SetupNumber,
		SessionNumber: stored.SessionNumber, KeyFingerprint: guardFingerprint, SourceRevision: &revision, Counter: &counter, CounterKind: &kind, Payload: []byte{1},
	}
	repo := NewDownlinkAttemptRepository(f.db)
	require.NoError(t, repo.Insert(ctx, attempt))
	g := &guardedAttempt{f: f, repo: repo, attempt: attempt, queID: queID}
	g.session = g.confirmedStationSession(t)
	return g
}

// confirmedStationSession opens a session of a station and records that it confirmed the endpoint as it stands.
func (g *guardedAttempt) confirmedStationSession(t *testing.T) int64 {
	t.Helper()
	var stationID, sessionID int64
	require.NoError(t, g.f.db.Get(&stationID, `
		INSERT INTO basestations (tenant_id, bs_eui, name, connection_type, service_center_url)
		VALUES ($1, $2, 'guard-bs', 'bssci', 'bssci://test') RETURNING id`, activationTestTenant, mioty.EUI64Bytes(testStationEUI)))
	require.NoError(t, g.f.db.Get(&sessionID, `
		INSERT INTO basestation_sessions (basestation_id, tenant_id, sn_bs_uuid, sn_sc_uuid, sn_bs_op_id, sn_sc_op_id, status, can_resume, encoding, started_at)
		VALUES ($1, $2, $3, $4, 0, 0, 'active', true, 'msgpack', NOW()) RETURNING id`,
		stationID, activationTestTenant, make([]byte, 16), make([]byte, 16)))
	g.confirm(t, sessionID)
	return sessionID
}

func (g *guardedAttempt) confirm(t *testing.T, sessionID int64) {
	t.Helper()
	_, err := g.f.db.ExecContext(testutil.TestContext(), `
		INSERT INTO station_attachments (basestation_session_id, ep_eui, tenant_id, endpoint_id, decision, decided_at, setup_number, session_number, confirmed_at)
		SELECT $1, e.ep_eui, e.tenant_id, e.id, 'attached', e.attachment_changed_at, e.setup_number, e.session_number, NOW()
		FROM endpoints e WHERE e.id = $2
		ON CONFLICT (basestation_session_id, ep_eui) DO UPDATE
		SET decided_at = EXCLUDED.decided_at, setup_number = EXCLUDED.setup_number, session_number = EXCLUDED.session_number`,
		sessionID, g.attempt.EndpointID)
	require.NoError(t, err)
}

func (g *guardedAttempt) handOver(t *testing.T) bool {
	t.Helper()
	moved, err := g.repo.HandOver(testutil.TestContext(), activationTestTenant, g.attempt.ID, []byte{1, 2, 3, 4, 5, 6, 7, 8}, g.session)
	require.NoError(t, err)
	return moved
}

func TestHandOver_PassesWhileWhatTheAttemptWasPreparedAgainstHolds(t *testing.T) {
	g := newGuardedAttempt(t)
	assert.True(t, g.handOver(t))
}

func TestHandOver_IsRefusedWhenTheEndpointChangedSincePreparing(t *testing.T) {
	changes := map[string]string{
		"draining began":     `UPDATE endpoints SET rules_status = 'draining' WHERE id = $1`,
		"back on old rules":  `UPDATE endpoints SET rules_status = 'previous' WHERE id = $1`,
		"setup changed":      `UPDATE endpoints SET setup_number = setup_number + 1 WHERE id = $1`,
		"session changed":    `UPDATE endpoints SET session_number = session_number + 1 WHERE id = $1`,
		"source revision up": `UPDATE command_sources SET revision = 2 WHERE endpoint_id = $1`,
		"source row removed": `DELETE FROM command_sources WHERE endpoint_id = $1`,
	}
	for name, statement := range changes {
		t.Run(name, func(t *testing.T) {
			g := newGuardedAttempt(t)
			_, err := g.f.db.ExecContext(testutil.TestContext(), statement, g.attempt.EndpointID)
			require.NoError(t, err)
			assert.False(t, g.handOver(t))
			latest, err := g.repo.Latest(testutil.TestContext(), activationTestTenant, g.attempt.DownlinkID)
			require.NoError(t, err)
			assert.Equal(t, models.AttemptPrepared, latest.Status, "a refused handover leaves the attempt as it was")
		})
	}
}

func TestGiveUp_EndsOnlyAnAttemptInTheStateTheCallerSaw(t *testing.T) {
	g := newGuardedAttempt(t)
	ctx := testutil.TestContext()
	moved, err := g.repo.GiveUp(ctx, activationTestTenant, g.attempt.ID, models.AttemptHandedOver)
	require.NoError(t, err)
	assert.False(t, moved, "a prepared attempt is not in the state the caller saw")

	require.True(t, g.handOver(t))
	moved, err = g.repo.GiveUp(ctx, activationTestTenant, g.attempt.ID, models.AttemptHandedOver)
	require.NoError(t, err)
	assert.True(t, moved)
	latest, err := g.repo.Latest(ctx, activationTestTenant, g.attempt.DownlinkID)
	require.NoError(t, err)
	assert.Equal(t, attemptBurned, latest.Status)
}

func TestBurnStalePrepared_ReturnsTheCommandToPendingAndSparesTheHandedOver(t *testing.T) {
	g := newGuardedAttempt(t)
	ctx := testutil.TestContext()
	burned, err := g.repo.BurnStalePrepared(ctx, time.Now().Add(-time.Hour))
	require.NoError(t, err)
	assert.Zero(t, burned, "a fresh attempt is still being prepared")

	burned, err = g.repo.BurnStalePrepared(ctx, time.Now().Add(time.Minute))
	require.NoError(t, err)
	assert.Equal(t, int64(1), burned)
	assert.Equal(t, "pending", g.queueStatus(t))

	second := newGuardedAttempt(t)
	require.True(t, second.handOver(t))
	burned, err = second.repo.BurnStalePrepared(ctx, time.Now().Add(time.Minute))
	require.NoError(t, err)
	assert.Zero(t, burned)
	assert.Equal(t, "reserved", second.queueStatus(t))
}

func (g *guardedAttempt) queueStatus(t *testing.T) string {
	t.Helper()
	var status string
	require.NoError(t, g.f.db.Get(&status, `SELECT status FROM downlink_queue WHERE que_id = $1`, g.queID))
	return status
}

func (g *guardedAttempt) attemptStatus(t *testing.T) models.AttemptStatus {
	t.Helper()
	latest, err := g.repo.Latest(testutil.TestContext(), activationTestTenant, g.attempt.DownlinkID)
	require.NoError(t, err)
	return latest.Status
}

func TestRelease_ANewSessionOfTheStationEndsItsAttemptsInTheStatementThatFreesTheirCommands(t *testing.T) {
	reservations := func(g *guardedAttempt) *DownlinkReservations {
		return &DownlinkReservations{db: g.f.db, clock: clock.SystemClock{}}
	}
	t.Run("reserved", func(t *testing.T) {
		g := newGuardedAttempt(t)
		require.True(t, g.handOver(t))
		released, err := reservations(g).ReleaseStationReservations(testutil.TestContext(), testStationEUI, nil)
		require.NoError(t, err)
		assert.Len(t, released, 1)
		assert.Equal(t, "pending", g.queueStatus(t))
		assert.Equal(t, attemptBurned, g.attemptStatus(t))
	})
	t.Run("kept by a resumed session", func(t *testing.T) {
		g := newGuardedAttempt(t)
		require.True(t, g.handOver(t))
		released, err := reservations(g).ReleaseStationReservations(testutil.TestContext(), testStationEUI, []int64{g.queID})
		require.NoError(t, err)
		assert.Empty(t, released)
		assert.Equal(t, models.AttemptHandedOver, g.attemptStatus(t))
	})
	t.Run("queued", func(t *testing.T) {
		g := newGuardedAttempt(t)
		require.True(t, g.handOver(t))
		_, err := g.f.db.ExecContext(testutil.TestContext(), `UPDATE downlink_queue SET status = 'queued' WHERE que_id = $1`, g.queID)
		require.NoError(t, err)
		released, err := reservations(g).ReleaseStationQueue(testutil.TestContext(), testStationEUI)
		require.NoError(t, err)
		assert.Len(t, released, 1)
		assert.Equal(t, attemptBurned, g.attemptStatus(t))
	})
}

func TestLockNextPendingDownlink_WaitsForARowBeingEditedInsteadOfSkippingIt(t *testing.T) {
	f := newActivationFixture(t)
	f.endpoint.ID = f.stored(t).ID
	queueCommand(t, f)
	ctx := testutil.TestContext()
	editor, err := f.db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	_, err = editor.ExecContext(ctx, `UPDATE downlink_queue SET priority = 2 WHERE ep_eui = $1`, f.endpoint.EUI[:])
	require.NoError(t, err)

	found := make(chan error, 1)
	go func() {
		_, lockErr := (&DownlinkReservations{db: f.db, clock: clock.SystemClock{}}).LockNextPendingDownlink(ctx, activationTestTenant, f.endpoint.EUI[:])
		found <- lockErr
	}()
	select {
	case early := <-found:
		t.Fatalf("the next command was taken while the first was being edited: %v", early)
	case <-time.After(editWaitProbe):
	}
	require.NoError(t, editor.Commit())
	lockErr := <-found
	assert.NoError(t, lockErr)
}

func TestReadReadingFacts_OnlyAnAcceptedReadingOpensAWindow(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	arrived, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 7, "a"), nil)
	require.NoError(t, err)
	f.settleAfterDeadline(t, f.store, firstCandidate{})

	facts, err := readReadingFacts(ctx, f.db, transmissionTenant, arrived.ReadingID.String())
	require.NoError(t, err)
	assert.Equal(t, int64(7), facts.PacketCnt)

	_, err = f.db.ExecContext(ctx, `UPDATE uplink_transmissions SET is_accepted = FALSE`)
	require.NoError(t, err)
	_, err = readReadingFacts(ctx, f.db, transmissionTenant, arrived.ReadingID.String())
	assert.ErrorIs(t, err, storage.ErrNotFound)
}

func TestGiveUp_FreesTheCommandOnlyForTheCallThatEndedTheAttempt(t *testing.T) {
	g := newGuardedAttempt(t)
	ctx := testutil.TestContext()
	require.True(t, g.handOver(t))
	ended, err := g.repo.GiveUp(ctx, activationTestTenant, g.attempt.ID, models.AttemptHandedOver)
	require.NoError(t, err)
	require.True(t, ended)
	var status string
	require.NoError(t, g.f.db.GetContext(ctx, &status, `SELECT status FROM downlink_queue WHERE id = $1`, g.attempt.DownlinkID))
	assert.Equal(t, "pending", status)

	_, err = g.f.db.ExecContext(ctx, `UPDATE downlink_queue SET status = 'reserved' WHERE id = $1`, g.attempt.DownlinkID)
	require.NoError(t, err)
	ended, err = g.repo.GiveUp(ctx, activationTestTenant, g.attempt.ID, models.AttemptHandedOver)
	require.NoError(t, err)
	assert.False(t, ended)
	require.NoError(t, g.f.db.GetContext(ctx, &status, `SELECT status FROM downlink_queue WHERE id = $1`, g.attempt.DownlinkID))
	assert.Equal(t, "reserved", status, "a second call frees nothing: the command belongs to a newer attempt")
}

func TestSettleAttempts_FollowsWhatTheStationAndTheEndpointAnswered(t *testing.T) {
	setRow := func(t *testing.T, g *guardedAttempt, set string) {
		t.Helper()
		_, err := g.f.db.ExecContext(testutil.TestContext(), `UPDATE downlink_queue SET `+set+` WHERE que_id = $1`, g.queID)
		require.NoError(t, err)
	}
	settle := func(t *testing.T, g *guardedAttempt) int64 {
		t.Helper()
		changed, err := g.repo.SettleAttempts(testutil.TestContext(), time.Now().Add(-time.Hour))
		require.NoError(t, err)
		return changed
	}
	latest := func(t *testing.T, g *guardedAttempt) *models.DownlinkAttempt {
		t.Helper()
		attempt, err := g.repo.Latest(testutil.TestContext(), activationTestTenant, g.attempt.DownlinkID)
		require.NoError(t, err)
		return attempt
	}

	t.Run("accepted by the station but not sent", func(t *testing.T) {
		g := newGuardedAttempt(t)
		require.True(t, g.handOver(t))
		setRow(t, g, `status = 'queued', acknowledged_at = NOW()`)
		assert.Equal(t, int64(1), settle(t, g))
		attempt := latest(t, g)
		assert.Equal(t, models.AttemptHandedOver, attempt.Status)
		assert.NotNil(t, attempt.StationAcceptedAt)
		assert.Nil(t, attempt.RadioSentAt)
		assert.Zero(t, settle(t, g), "a second pass changes nothing")
	})
	t.Run("sent, then acknowledged by the endpoint", func(t *testing.T) {
		g := newGuardedAttempt(t)
		require.True(t, g.handOver(t))
		setRow(t, g, `status = 'transmitted', result = 'sent', transmitted_at = NOW()`)
		settle(t, g)
		attempt := latest(t, g)
		assert.Equal(t, attemptSettled, attempt.Status)
		assert.NotNil(t, attempt.RadioSentAt)
		assert.Nil(t, attempt.EndpointAcknowledgedAt)
		setRow(t, g, `endpoint_acked_at = NOW()`)
		assert.Equal(t, int64(1), settle(t, g))
		assert.NotNil(t, latest(t, g).EndpointAcknowledgedAt)
		assert.Zero(t, settle(t, g))
	})
	t.Run("reported expired or invalid by the station", func(t *testing.T) {
		g := newGuardedAttempt(t)
		require.True(t, g.handOver(t))
		setRow(t, g, `status = 'expired', result = 'expired'`)
		settle(t, g)
		attempt := latest(t, g)
		assert.Equal(t, attemptSettled, attempt.Status)
		assert.Nil(t, attempt.RadioSentAt, "nothing was sent")
	})
	t.Run("taken back or refused by the station", func(t *testing.T) {
		g := newGuardedAttempt(t)
		require.True(t, g.handOver(t))
		setRow(t, g, `status = 'revoked'`)
		settle(t, g)
		assert.Equal(t, attemptBurned, g.attemptStatus(t))
	})
	t.Run("an attempt of an older registration is left alone", func(t *testing.T) {
		g := newGuardedAttempt(t)
		require.True(t, g.handOver(t))
		_, err := g.repo.GiveUp(testutil.TestContext(), activationTestTenant, g.attempt.ID, models.AttemptHandedOver)
		require.NoError(t, err)
		setRow(t, g, `status = 'transmitted', result = 'sent', transmitted_at = NOW(), endpoint_acked_at = NOW()`)
		assert.Zero(t, settle(t, g))
		assert.Equal(t, attemptBurned, g.attemptStatus(t))
	})
	t.Run("an old settled attempt is not read again, a recent one still gains a late acknowledgment", func(t *testing.T) {
		old, recent := newGuardedAttempt(t), newGuardedAttempt(t)
		for _, g := range []*guardedAttempt{old, recent} {
			require.True(t, g.handOver(t))
			setRow(t, g, `status = 'transmitted', result = 'sent', transmitted_at = NOW()`)
			settle(t, g)
			setRow(t, g, `endpoint_acked_at = NOW()`)
		}
		_, err := old.f.db.ExecContext(testutil.TestContext(),
			`UPDATE downlink_transmissions SET updated_at = NOW() - interval '2 hours' WHERE id = $1`, old.attempt.ID)
		require.NoError(t, err)
		var before time.Time
		require.NoError(t, old.f.db.Get(&before, `SELECT updated_at FROM downlink_transmissions WHERE id = $1`, old.attempt.ID))

		settle(t, recent)
		assert.NotNil(t, latest(t, recent).EndpointAcknowledgedAt)
		var after time.Time
		require.NoError(t, old.f.db.Get(&after, `SELECT updated_at FROM downlink_transmissions WHERE id = $1`, old.attempt.ID))
		assert.True(t, before.Equal(after), "the old attempt keeps its updated_at")
		assert.Nil(t, latest(t, old).EndpointAcknowledgedAt)
	})
}

func TestHandOver_NeedsTheStationSessionToHaveConfirmedExactlyThisEndpointNow(t *testing.T) {
	ctx := testutil.TestContext()
	t.Run("not confirmed by a session that knows nothing of it", func(t *testing.T) {
		g := newGuardedAttempt(t)
		_, err := g.f.db.ExecContext(ctx, `DELETE FROM station_attachments`)
		require.NoError(t, err)
		assert.False(t, g.handOver(t))
		held, err := (&DownlinkPreparation{}).stationConfirmedBy(ctx, g.f.db, g.session, g.attempt.EndpointID)
		require.NoError(t, err)
		assert.False(t, held, "a session whose state is unknown and has no row does not get the command")
	})
	t.Run("confirmed for the former session of the endpoint", func(t *testing.T) {
		g := newGuardedAttempt(t)
		_, err := g.f.db.ExecContext(ctx, `UPDATE endpoints SET session_number = session_number + 1 WHERE id = $1`, g.attempt.EndpointID)
		require.NoError(t, err)
		assert.False(t, g.handOver(t))
	})
	t.Run("confirmed again after the new session", func(t *testing.T) {
		g := newGuardedAttempt(t)
		_, err := g.f.db.ExecContext(ctx, `UPDATE endpoints SET session_number = session_number + 1 WHERE id = $1`, g.attempt.EndpointID)
		require.NoError(t, err)
		g.confirm(t, g.session)
		held, err := (&DownlinkPreparation{}).stationConfirmedBy(ctx, g.f.db, g.session, g.attempt.EndpointID)
		require.NoError(t, err)
		assert.True(t, held)
	})
	t.Run("confirmed by another session of the station", func(t *testing.T) {
		g := newGuardedAttempt(t)
		held, err := (&DownlinkPreparation{}).stationConfirmedBy(ctx, g.f.db, g.session+1000, g.attempt.EndpointID)
		require.NoError(t, err)
		assert.False(t, held)
	})
}
