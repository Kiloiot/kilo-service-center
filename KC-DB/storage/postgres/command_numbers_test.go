package postgres

import (
	"crypto/sha256"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/testsupport"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	numbersOtherTenant = int64(20202)
	numbersLastUsed    = uint32(7)
)

// numbersNaming names a key's counter from a plain hash of the key, so a test can compute the name of any key.
var numbersNaming = KeyNaming{
	Check: func(appKey []byte) []byte {
		sum := sha256.Sum256(appKey)
		return sum[:]
	},
	Fingerprint: func(check []byte, epEUI uint64) []byte {
		sum := sha256.Sum256(append(append([]byte{}, check...), []byte(strconv.FormatUint(epEUI, 16))...))
		return sum[:]
	},
}

type numbersFixture struct {
	*decisionFixture
	counters *ApplicationKeyCounterRepository
}

func newNumbersFixture(t *testing.T) *numbersFixture {
	t.Helper()
	f := &numbersFixture{decisionFixture: newDecisionFixture(t)}
	f.activations.UseKeyNaming(numbersNaming)
	f.decisions.UseKeyNaming(numbersNaming)
	f.counters = NewApplicationKeyCounterRepository(f.db)
	return f
}

func (f *numbersFixture) fingerprintOf(key []byte) models.KeyFingerprint {
	return models.KeyFingerprint(numbersNaming.Fingerprint(numbersNaming.Check(key), f.endpoint.EUI.ToUint64()))
}

// queue stores a command of the device number under a company and a status.
func (f *numbersFixture) queue(t *testing.T, tenantID int64, status, source string) {
	t.Helper()
	_, err := f.db.Exec(`INSERT INTO downlink_queue (ep_eui, tenant_id, organization_id, payload, status, source_type, earliest_at, latest_at)
		VALUES ($1, $2, gen_random_uuid(), '\x01', $3, $4, now(), now() + interval '1 hour')`, f.endpoint.EUI[:], tenantID, status, source)
	require.NoError(t, err)
}

func (f *numbersFixture) switchOver(t *testing.T) {
	t.Helper()
	ctx := testutil.TestContext()
	require.NoError(t, f.activations.StartDraining(ctx, f.approval(t)))
	open, err := f.activations.Activate(ctx, activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)
	require.Empty(t, open)
}

func (f *numbersFixture) next(t *testing.T, key []byte) (uint32, error) {
	t.Helper()
	number, _, err := f.counters.Reserve(testutil.TestContext(), f.fingerprintOf(key), models.CounterDownlink)
	return number, err
}

func TestSwitch_ACommandSentThroughThePageClosesTheCounterUntilANumberIsNamed(t *testing.T) {
	f := newNumbersFixture(t)
	f.queue(t, activationTestTenant, "transmitted", "kilocenter")
	f.switchOver(t)

	_, err := f.next(t, activationTestKey)
	assert.ErrorIs(t, err, storage.ErrCounterUnproven)

	last := numbersLastUsed
	_, err = f.decide(t, models.CommandSourceDecision{Type: models.SourceKiloCenter, LastUsedNumber: &last})
	require.NoError(t, err)
	number, err := f.next(t, activationTestKey)
	require.NoError(t, err)
	assert.Equal(t, numbersLastUsed+1, number, "the number after the one named")
}

func TestSwitch_OnlyAPendingCommandLeavesTheCounterEmpty(t *testing.T) {
	f := newNumbersFixture(t)
	f.queue(t, activationTestTenant, "pending", "kilocenter")
	f.switchOver(t)

	number, err := f.next(t, activationTestKey)
	require.NoError(t, err)
	assert.Zero(t, number)
}

func TestSwitch_ACommandSentUnderAnotherCompanyClosesTheCounterAndShowsNothingElse(t *testing.T) {
	f := newNumbersFixture(t)
	createTestTenant(t, f.db, numbersOtherTenant, "OtherCompany")
	f.queue(t, numbersOtherTenant, "transmitted", "application_center")
	f.switchOver(t)

	_, err := f.next(t, activationTestKey)
	assert.ErrorIs(t, err, storage.ErrCounterUnproven)
	own, err := f.activations.CommandsSentBefore(testutil.TestContext(), activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)
	assert.False(t, own, "the finding names only this company's commands")
}

func TestSwitch_ACommandSentBeforeANewKeyDoesNotCloseTheCounterOfTheNewKey(t *testing.T) {
	f := newNumbersFixture(t)
	f.queue(t, activationTestTenant, "transmitted", "kilocenter")
	changed := f.stored(t)
	changed.AppKey, changed.AppKeyEdit = activationOtherKey, models.KeyReplaced
	require.NoError(t, f.endpoints.Update(testutil.TestContext(), changed))
	f.switchOver(t)

	number, err := f.next(t, activationOtherKey)
	require.NoError(t, err)
	assert.Zero(t, number)
}

func TestCommandsSentBefore_SeesACommandSentUnderThePresentKey(t *testing.T) {
	f := newNumbersFixture(t)
	ctx := testutil.TestContext()
	before, err := f.activations.CommandsSentBefore(ctx, activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)
	assert.False(t, before)

	f.queue(t, activationTestTenant, "queued", "kilocenter")
	after, err := f.activations.CommandsSentBefore(ctx, activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)
	assert.True(t, after)
}

// eraseKey leaves a rolling device the way its first join does: the original key is gone and the chain keeps its check value.
func (f *numbersFixture) eraseKey(t *testing.T) {
	t.Helper()
	_, err := f.db.Exec(`UPDATE endpoints SET app_key = NULL WHERE id = $1`, f.endpoint.ID)
	require.NoError(t, err)
	chain := NewApplicationSessionKeyRepository(f.db, testsupport.TestCipher())
	require.NoError(t, chain.Save(testutil.TestContext(), &models.ApplicationSessionKey{
		TenantID: activationTestTenant, EndpointID: f.endpoint.ID, AppKeyCheck: numbersNaming.Check(activationTestKey), AttachCnt: 1, SessionKey: activationTestKey,
	}))
}

func TestDecide_ADeviceWhoseKeyIsErasedIsDecidedUnderTheKeyItsChainFollows(t *testing.T) {
	f := newNumbersFixture(t)
	before, err := f.decide(t, models.CommandSourceDecision{Type: models.SourceKiloCenter})
	require.NoError(t, err)
	f.eraseKey(t)

	last := numbersLastUsed
	after, err := f.decide(t, models.CommandSourceDecision{Type: models.SourceKiloCenter, LastUsedNumber: &last})
	require.NoError(t, err)

	assert.Equal(t, before.KeyFingerprint, after.KeyFingerprint, "the same key as before it was erased")
	assert.Equal(t, f.fingerprintOf(activationTestKey), after.KeyFingerprint)
	number, err := f.next(t, activationTestKey)
	require.NoError(t, err)
	assert.Equal(t, numbersLastUsed+1, number)
}

func TestDecide_AnApplicationCenterForADeviceWhoseKeyIsErased(t *testing.T) {
	f := newNumbersFixture(t)
	f.eraseKey(t)

	decided, err := f.decide(t, models.CommandSourceDecision{Type: models.SourceApplicationCenter, ACEUI: decisionCenterEUI})
	require.NoError(t, err)

	assert.Equal(t, models.SourceApplicationCenter, decided.Type)
	assert.Equal(t, f.fingerprintOf(activationTestKey), decided.KeyFingerprint)
}

func TestDecide_ADeviceWithNeitherAStoredKeyNorAChainIsRefused(t *testing.T) {
	f := newNumbersFixture(t)
	_, err := f.db.Exec(`UPDATE endpoints SET app_key = NULL WHERE id = $1`, f.endpoint.ID)
	require.NoError(t, err)

	_, err = f.decide(t, models.CommandSourceDecision{Type: models.SourceKiloCenter})

	assert.ErrorIs(t, err, storage.ErrNoKeyFingerprint)
}

func TestSwitch_ADeviceWhoseKeyIsErasedClosesTheCounterOfTheKeyItsChainFollows(t *testing.T) {
	f := newNumbersFixture(t)
	f.eraseKey(t)
	f.queue(t, activationTestTenant, "transmitted", "kilocenter")
	f.switchOver(t)

	_, err := f.next(t, activationTestKey)
	assert.ErrorIs(t, err, storage.ErrCounterUnproven)
}

func TestDecide_ADecisionMadeBeforeTheErasureStillCoversACommandQueuedAfterIt(t *testing.T) {
	f := newNumbersFixture(t)
	decided, err := f.decide(t, models.CommandSourceDecision{Type: models.SourceKiloCenter})
	require.NoError(t, err)
	f.eraseKey(t)

	stored, err := NewCommandSourceRepository(f.db).Get(testutil.TestContext(), activationTestTenant, f.endpoint.ID, f.fingerprintOf(activationTestKey))
	require.NoError(t, err)
	assert.Equal(t, decided.Revision, stored.Revision, "the decision is found under the key the chain follows")
}
