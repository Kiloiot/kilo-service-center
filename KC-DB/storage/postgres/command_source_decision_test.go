package postgres

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	decisionLastUsed     = uint32(41)
	decisionLowerLast    = uint32(7)
	decisionFirstQueID   = int64(9001)
	decisionQueuedLifing = time.Hour
)

var decisionCenterEUI = []byte{0x70, 0xB3, 0xD5, 0x9C, 0xD0, 0, 0, 1}

type decisionFixture struct {
	*activationFixture
	decisions *CommandSourceDecisions
}

func newDecisionFixture(t *testing.T) *decisionFixture {
	t.Helper()
	f := &decisionFixture{activationFixture: newActivationFixture(t)}
	f.decisions = NewCommandSourceDecisions(f.db, f.endpoints)
	f.decisions.UseKeyNaming(KeyNaming{Check: func(appKey []byte) []byte { return appKey }, Fingerprint: func(check []byte, epEUI uint64) []byte {
		sum := sha256.Sum256(append(append([]byte{}, check...), []byte(strconv.FormatUint(epEUI, 16))...))
		return sum[:]
	}})
	return f
}

func (f *decisionFixture) decide(t *testing.T, decision models.CommandSourceDecision) (*models.CommandSource, error) {
	t.Helper()
	decision.TenantID, decision.EndpointID = activationTestTenant, f.endpoint.ID
	return f.decisions.Decide(testutil.TestContext(), decision)
}

// queueCommand stores a pending command under a source and returns its queue id.
func (f *decisionFixture) queueCommand(t *testing.T, queID int64, source models.SourceType, revision *int64) {
	t.Helper()
	_, err := f.db.Exec(`INSERT INTO downlink_queue (que_id, ep_eui, tenant_id, organization_id, payload, status, earliest_at, latest_at, source_type, source_revision)
		VALUES ($1, $2, $3, gen_random_uuid(), '\x01', 'pending', now(), now() + interval '1 hour', $4, $5)`,
		queID, f.endpoint.EUI[:], activationTestTenant, source, revision)
	require.NoError(t, err)
}

func (f *decisionFixture) holdOf(t *testing.T, queID int64) string {
	t.Helper()
	var reason *string
	require.NoError(t, f.db.Get(&reason, `SELECT hold_reason FROM downlink_queue WHERE que_id = $1`, queID))
	if reason == nil {
		return ""
	}
	return *reason
}

func TestDecide_RecordsTheSourceAndRaisesItsRevisionOnlyWhenItChanges(t *testing.T) {
	f := newDecisionFixture(t)

	first, err := f.decide(t, models.CommandSourceDecision{Type: models.SourceApplicationCenter, ACEUI: decisionCenterEUI})
	require.NoError(t, err)
	again, err := f.decide(t, models.CommandSourceDecision{Type: models.SourceApplicationCenter, ACEUI: decisionCenterEUI})
	require.NoError(t, err)
	changed, err := f.decide(t, models.CommandSourceDecision{Type: models.SourceKiloCenter})
	require.NoError(t, err)

	assert.Equal(t, int64(1), first.Revision)
	assert.Equal(t, int64(1), again.Revision, "repeating the decision changes nothing")
	assert.Equal(t, models.SourceApplicationCenter, again.Type)
	assert.Equal(t, int64(2), changed.Revision)
	assert.Empty(t, changed.ACEUI)
}

func TestDecide_HoldsTheCommandsQueuedUnderAnotherSourceAndNoOthers(t *testing.T) {
	f := newDecisionFixture(t)
	_, err := f.db.Exec(`UPDATE endpoints SET rules_status = $1 WHERE id = $2`, models.RulesActive, f.endpoint.ID)
	require.NoError(t, err)
	f.queueCommand(t, decisionFirstQueID, models.SourceKiloCenter, nil)
	f.queueCommand(t, decisionFirstQueID+1, models.SourceApplicationCenter, nil)

	decided, err := f.decide(t, models.CommandSourceDecision{Type: models.SourceApplicationCenter, ACEUI: decisionCenterEUI})
	require.NoError(t, err)
	f.queueCommand(t, decisionFirstQueID+2, models.SourceApplicationCenter, &decided.Revision)
	_, err = f.decide(t, models.CommandSourceDecision{Type: models.SourceApplicationCenter, ACEUI: decisionCenterEUI})
	require.NoError(t, err)

	assert.Equal(t, string(models.HoldSourceChanged), f.holdOf(t, decisionFirstQueID), "queued before any decision")
	assert.Equal(t, string(models.HoldSourceChanged), f.holdOf(t, decisionFirstQueID+1), "a center command queued before anyone decided")
	assert.Empty(t, f.holdOf(t, decisionFirstQueID+2), "queued under the revision in force")
}

func TestDecide_ACounterIsClosedUntilANumberIsProvenAndNeverLowered(t *testing.T) {
	f := newDecisionFixture(t)
	counters := NewApplicationKeyCounterRepository(f.db)
	last := decisionLastUsed

	decided, err := f.decide(t, models.CommandSourceDecision{Type: models.SourceApplicationCenter, ACEUI: decisionCenterEUI, LastUsedNumber: &last})
	require.NoError(t, err)
	number, _, err := counters.Reserve(testutil.TestContext(), decided.KeyFingerprint, models.CounterDownlink)
	require.NoError(t, err)
	assert.Equal(t, decisionLastUsed+1, number, "the next number follows the proven one")

	_, err = f.decide(t, models.CommandSourceDecision{Type: models.SourceKiloCenter})
	require.NoError(t, err)
	_, _, err = counters.Reserve(testutil.TestContext(), decided.KeyFingerprint, models.CounterDownlink)
	assert.ErrorIs(t, err, storage.ErrCounterUnproven, "a change of source without a proven number keeps the counter closed")

	lower := decisionLowerLast
	_, err = f.decide(t, models.CommandSourceDecision{Type: models.SourceApplicationCenter, ACEUI: decisionCenterEUI, LastUsedNumber: &lower})
	assert.ErrorIs(t, err, storage.ErrCounterBelowLast)
	stored, err := NewCommandSourceRepository(f.db).Get(testutil.TestContext(), activationTestTenant, f.endpoint.ID, decided.KeyFingerprint)
	require.NoError(t, err)
	assert.Equal(t, models.SourceKiloCenter, stored.Type, "a refused number leaves the earlier decision in place")
}

func TestDecide_ANewKeyStartsClean(t *testing.T) {
	f := newDecisionFixture(t)
	counters := NewApplicationKeyCounterRepository(f.db)
	last := decisionLastUsed
	old, err := f.decide(t, models.CommandSourceDecision{Type: models.SourceApplicationCenter, ACEUI: decisionCenterEUI, LastUsedNumber: &last})
	require.NoError(t, err)
	changed := f.stored(t)
	changed.AppKey, changed.AppKeyEdit = activationOtherKey, models.KeyReplaced
	require.NoError(t, f.endpoints.Update(testutil.TestContext(), changed))

	fresh, err := f.decide(t, models.CommandSourceDecision{Type: models.SourceKiloCenter})
	require.NoError(t, err)

	assert.NotEqual(t, old.KeyFingerprint, fresh.KeyFingerprint)
	assert.Equal(t, int64(1), fresh.Revision, "the decision of the old key does not carry over")
	number, _, err := counters.Reserve(testutil.TestContext(), fresh.KeyFingerprint, models.CounterDownlink)
	require.NoError(t, err)
	assert.Zero(t, number)
}

func TestDecide_AnotherCompanysEndpointIsNotFoundAndAKeylessOneIsRefused(t *testing.T) {
	f := newDecisionFixture(t)

	_, err := f.decisions.Decide(testutil.TestContext(), models.CommandSourceDecision{
		TenantID: activationTestTenant + 1, EndpointID: f.endpoint.ID, Type: models.SourceKiloCenter,
	})
	assert.ErrorIs(t, err, storage.ErrNotFound)

	keyless := f.stored(t)
	keyless.AppKeyEdit = models.KeyCleared
	require.NoError(t, f.endpoints.Update(testutil.TestContext(), keyless))
	_, err = f.decide(t, models.CommandSourceDecision{Type: models.SourceKiloCenter})
	assert.ErrorIs(t, err, storage.ErrNoKeyFingerprint)
}

func TestEnqueueDownlink_StoresWhoProtectsTheCommand(t *testing.T) {
	f := newDecisionFixture(t)
	orgID := uuid.New()
	_, err := f.db.Exec(`INSERT INTO organizations (org_id, tenant_id, name) VALUES ($1, $2, $3)`, orgID, activationTestTenant, "decision-org")
	require.NoError(t, err)
	writer := &DownlinkQueueWriter{db: f.db, clock: clock.SystemClock{}}
	revision := int64(3)
	command := func(queID int64, source string, rev *int64) *storage.DownlinkMessage {
		return &storage.DownlinkMessage{
			EPEUI: hex.EncodeToString(f.endpoint.EUI[:]), TenantID: strconv.FormatInt(activationTestTenant, 10), OrganizationID: &orgID,
			QueID: queID, Status: "pending", Payload: []byte{1}, SourceType: source, SourceRevision: rev,
		}
	}

	_, err = writer.EnqueueDownlink(testutil.TestContext(), command(decisionFirstQueID, string(models.SourceApplicationCenter), &revision), decisionQueuedLifing)
	require.NoError(t, err)
	_, err = writer.EnqueueDownlink(testutil.TestContext(), command(decisionFirstQueID+1, "", nil), decisionQueuedLifing)
	require.NoError(t, err)

	var stored struct {
		SourceType     string `db:"source_type"`
		SourceRevision *int64 `db:"source_revision"`
	}
	require.NoError(t, f.db.Get(&stored, `SELECT source_type, source_revision FROM downlink_queue WHERE que_id = $1`, decisionFirstQueID))
	assert.Equal(t, string(models.SourceApplicationCenter), stored.SourceType)
	assert.Equal(t, &revision, stored.SourceRevision)
	require.NoError(t, f.db.Get(&stored, `SELECT source_type, source_revision FROM downlink_queue WHERE que_id = $1`, decisionFirstQueID+1))
	assert.Equal(t, string(models.SourceKiloCenter), stored.SourceType, "a command that names no source is KiloCenter's")
	assert.Nil(t, stored.SourceRevision)
}

func TestCommandsUndecided_NamesAnEndpointWhoseCenterCommandsNobodyDecidedAbout(t *testing.T) {
	f := newDecisionFixture(t)
	undecided := func() bool {
		got, err := f.activations.CommandsUndecided(testutil.TestContext(), activationTestTenant, f.endpoint.ID)
		require.NoError(t, err)
		return got
	}

	f.queueCommand(t, decisionFirstQueID, models.SourceKiloCenter, nil)
	assert.False(t, undecided(), "page commands need no decision")

	f.queueCommand(t, decisionFirstQueID+1, models.SourceApplicationCenter, nil)
	assert.True(t, undecided())

	_, err := f.decide(t, models.CommandSourceDecision{Type: models.SourceApplicationCenter, ACEUI: decisionCenterEUI})
	require.NoError(t, err)
	assert.False(t, undecided(), "decided")
}

func TestDecide_OnThePreviousRulesNothingIsHeldAndOtherwiseEveryRuleHolds(t *testing.T) {
	for _, tc := range []struct {
		rules models.RulesStatus
		held  bool
	}{{models.RulesPrevious, false}, {models.RulesDraining, true}, {models.RulesActive, true}} {
		f := newDecisionFixture(t)
		_, err := f.db.Exec(`UPDATE endpoints SET rules_status = $1 WHERE id = $2`, tc.rules, f.endpoint.ID)
		require.NoError(t, err)
		f.queueCommand(t, decisionFirstQueID, models.SourceKiloCenter, nil)

		_, err = f.decide(t, models.CommandSourceDecision{Type: models.SourceApplicationCenter, ACEUI: decisionCenterEUI})

		require.NoError(t, err, tc.rules)
		want := ""
		if tc.held {
			want = string(models.HoldSourceChanged)
		}
		assert.Equal(t, want, f.holdOf(t, decisionFirstQueID), tc.rules)
	}
}
