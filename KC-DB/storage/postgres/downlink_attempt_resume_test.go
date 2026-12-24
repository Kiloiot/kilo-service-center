package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const resumeOperation = int64(-5)

var resumeStation = []byte{1, 2, 3, 4, 5, 6, 7, 8}

// writtenAttempt is an attempt handed to a station in an operation, the way a dlDataQue is stored.
func writtenAttempt(t *testing.T) *guardedAttempt {
	t.Helper()
	g := newGuardedAttempt(t)
	require.True(t, g.handOver(t))
	require.NoError(t, g.repo.RecordOperation(testutil.TestContext(), activationTestTenant, g.attempt.ID, resumeOperation))
	return g
}

func (g *guardedAttempt) standsOnResume(t *testing.T, now time.Time) bool {
	t.Helper()
	return g.commandStandsOnResume(t, g.queID, now)
}

func (g *guardedAttempt) commandStandsOnResume(t *testing.T, queID int64, now time.Time) bool {
	t.Helper()
	stands, err := g.repo.StandsOnResume(testutil.TestContext(), models.ResumedDownlink{
		TenantID: activationTestTenant, QueID: queID, OperationID: resumeOperation, BsEUI: resumeStation, StationSessionID: g.session,
	}, now)
	require.NoError(t, err)
	return stands
}

// A new session counts its operations from the start, so the operation ID of an ended command comes back with another one.
func TestStandsOnResume_AnEndedCommandWithTheSameOperationIDSaysNothingAboutAnotherCommand(t *testing.T) {
	g := writtenAttempt(t)
	_, err := g.f.db.ExecContext(testutil.TestContext(), `UPDATE downlink_transmissions SET status = 'settled' WHERE id = $1`, g.attempt.ID)
	require.NoError(t, err)

	assert.False(t, g.standsOnResume(t, time.Now()))

	_, err = g.f.db.ExecContext(testutil.TestContext(), `UPDATE endpoints SET rules_status = 'previous' WHERE id = $1`, g.attempt.EndpointID)
	require.NoError(t, err)
	assert.True(t, g.commandStandsOnResume(t, commandAt(t, g, mioty.DLQueueStatusReserved), time.Now()))
}

func TestStandsOnResume_ACrashBeforeTheOperationWasRecordedHidesNoChange(t *testing.T) {
	g := newGuardedAttempt(t)
	require.True(t, g.handOver(t))
	assert.True(t, g.standsOnResume(t, time.Now()))

	_, err := g.f.db.ExecContext(testutil.TestContext(), `UPDATE endpoints SET rules_status = 'draining' WHERE id = $1`, g.attempt.EndpointID)
	require.NoError(t, err)
	assert.False(t, g.standsOnResume(t, time.Now()))
}

func TestStandsOnResume_ACommandInTimeAndUnchangedMayBeWrittenAgain(t *testing.T) {
	g := writtenAttempt(t)
	_, err := g.f.db.ExecContext(testutil.TestContext(), `UPDATE downlink_transmissions SET latest_handover_at = $2 WHERE id = $1`,
		g.attempt.ID, time.Now().Add(time.Minute))
	require.NoError(t, err)

	assert.True(t, g.standsOnResume(t, time.Now()))
}

func TestStandsOnResume_ACommandWhoseWindowIsOverIsNotWrittenAgain(t *testing.T) {
	g := writtenAttempt(t)
	_, err := g.f.db.ExecContext(testutil.TestContext(), `UPDATE downlink_transmissions SET latest_handover_at = $2 WHERE id = $1`,
		g.attempt.ID, time.Now().Add(-time.Second))
	require.NoError(t, err)

	assert.False(t, g.standsOnResume(t, time.Now()))
}

func TestStandsOnResume_IsRefusedWhenWhatTheAttemptWasPreparedAgainstChanged(t *testing.T) {
	changes := map[string]string{
		"draining began":     `UPDATE endpoints SET rules_status = 'draining' WHERE id = $1`,
		"setup changed":      `UPDATE endpoints SET setup_number = setup_number + 1 WHERE id = $1`,
		"session changed":    `UPDATE endpoints SET session_number = session_number + 1 WHERE id = $1`,
		"source revision up": `UPDATE command_sources SET revision = 2 WHERE endpoint_id = $1`,
		"station forgot it":  `DELETE FROM station_attachments WHERE endpoint_id = $1`,
	}
	for name, statement := range changes {
		t.Run(name, func(t *testing.T) {
			g := writtenAttempt(t)
			_, err := g.f.db.ExecContext(testutil.TestContext(), statement, g.attempt.EndpointID)
			require.NoError(t, err)

			assert.False(t, g.standsOnResume(t, time.Now()))
		})
	}
}

func TestStandsOnResume_AnAttemptThatIsNoLongerHandedOverIsNotWrittenAgain(t *testing.T) {
	g := writtenAttempt(t)
	_, err := g.f.db.ExecContext(testutil.TestContext(), `UPDATE downlink_transmissions SET status = 'settled' WHERE id = $1`, g.attempt.ID)
	require.NoError(t, err)

	assert.False(t, g.standsOnResume(t, time.Now()))
}

// commandAt queues a command without an attempt that reached the given state.
func commandAt(t *testing.T, g *guardedAttempt, status mioty.DLQueueStatus) int64 {
	t.Helper()
	queID := queueCommand(t, g.f)
	_, err := g.f.db.ExecContext(testutil.TestContext(), `UPDATE downlink_queue SET status = $2 WHERE que_id = $1`, queID, status)
	require.NoError(t, err)
	return queID
}

func TestStandsOnResume_ACommandTheStationNoLongerHoldsIsNotWrittenAgainUnderThePreviousRules(t *testing.T) {
	g := newGuardedAttempt(t)
	_, err := g.f.db.ExecContext(testutil.TestContext(), `UPDATE endpoints SET rules_status = 'previous' WHERE id = $1`, g.attempt.EndpointID)
	require.NoError(t, err)

	for status, stands := range map[mioty.DLQueueStatus]bool{
		mioty.DLQueueStatusReserved: true, mioty.DLQueueStatusQueued: true, mioty.DLQueueStatusRevoking: true,
		mioty.DLQueueStatusPending: false, mioty.DLQueueStatusTransmitted: false, mioty.DLQueueStatusRevoked: false,
	} {
		assert.Equal(t, stands, g.commandStandsOnResume(t, commandAt(t, g, status), time.Now()), status)
	}
}

func TestStandsOnResume_ACommandWithoutAnAttemptStandsOnlyUnderThePreviousRules(t *testing.T) {
	g := newGuardedAttempt(t)
	queued := commandAt(t, g, mioty.DLQueueStatusReserved)
	for rules, stands := range map[models.RulesStatus]bool{
		models.RulesPrevious: true, models.RulesDraining: false, models.RulesActive: false,
	} {
		_, err := g.f.db.ExecContext(testutil.TestContext(), `UPDATE endpoints SET rules_status = $2 WHERE id = $1`, g.attempt.EndpointID, rules)
		require.NoError(t, err)

		assert.Equal(t, stands, g.commandStandsOnResume(t, queued, time.Now()), rules)
	}
}

func TestStandsOnResume_ACommandThatIsGoneIsNotWrittenAgain(t *testing.T) {
	g := newGuardedAttempt(t)
	queued := queueCommand(t, g.f)
	_, err := g.f.db.ExecContext(testutil.TestContext(), `DELETE FROM downlink_queue WHERE que_id = $1`, queued)
	require.NoError(t, err)

	assert.False(t, g.commandStandsOnResume(t, queued, time.Now()))
}
