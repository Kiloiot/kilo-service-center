package postgres

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/testsupport"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	activationTestTenant = int64(20201)
	activationApprover   = "admin@example.test"
	// The switch test bounds its whole run, how long it waits for the blocked row and how often it looks.
	reservationTestTimeout = 20 * time.Second
	reservationWaitLimit   = 10 * time.Second
	reservationPollEvery   = 20 * time.Millisecond
)

var (
	activationTestKey  = []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F, 0x10}
	activationOtherKey = []byte{0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19, 0x1A, 0x1B, 0x1C, 0x1D, 0x1E, 0x1F, 0x20}
)

type activationFixture struct {
	db          *sqlx.DB
	endpoints   *EndPointRepository
	activations *EndpointActivationRepository
	endpoint    *models.EndPoint
}

func newActivationFixture(t *testing.T) *activationFixture {
	t.Helper()
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db := setupEndpointTestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	createTestTenant(t, db, activationTestTenant, "ActivationTenant")
	f := &activationFixture{db: db, endpoints: NewEndPointRepository(db, testsupport.TestCipher(), clock.SystemClock{}, logger.Get())}
	f.activations = NewEndpointActivationRepository(db, f.endpoints, clock.SystemClock{})
	f.endpoint = &models.EndPoint{
		EUI: models.EUI{0x70, 0xB3, 0xD5, 0x67, 0x70, 0xAA, 0x02, 0x02}, Name: "Activation-EP", TenantID: activationTestTenant,
		NwkSnKey: activationTestKey, AppKey: activationTestKey, Tags: map[string]string{},
	}
	require.NoError(t, f.endpoints.Create(testutil.TestContext(), f.endpoint))
	return f
}

func (f *activationFixture) stored(t *testing.T) *models.EndPoint {
	t.Helper()
	endpoint, err := f.endpoints.GetByEUI(testutil.TestContext(), activationTestTenant, f.endpoint.EUI[:])
	require.NoError(t, err)
	return endpoint
}

func (f *activationFixture) approval(t *testing.T) *models.ActivationApproval {
	t.Helper()
	stored := f.stored(t)
	return &models.ActivationApproval{
		EndpointID: stored.ID, TenantID: activationTestTenant,
		SetupNumber: stored.SetupNumber, SessionNumber: stored.SessionNumber, ApprovedBy: activationApprover,
	}
}

func (f *activationFixture) queueDownlink(t *testing.T, status string) {
	t.Helper()
	_, err := f.db.Exec(`INSERT INTO downlink_queue (ep_eui, tenant_id, organization_id, payload, status, earliest_at, latest_at)
		VALUES ($1, $2, gen_random_uuid(), '\x01', $3, now(), now() + interval '1 hour')`, f.endpoint.EUI[:], activationTestTenant, status)
	require.NoError(t, err)
}

func TestEndpointSetup_NumbersOnlyRealChanges(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	created := f.stored(t)
	assert.Equal(t, int64(1), created.SetupNumber)
	assert.Zero(t, created.SessionNumber)
	assert.Equal(t, models.ApplicationKeyReady, created.ApplicationKeyStatus)
	assert.Equal(t, models.RulesPrevious, created.RulesStatus)

	steps := []struct {
		name  string
		edit  func(*models.EndPoint)
		setup int64
		key   models.ApplicationKeyStatus
	}{
		{"a new name", func(e *models.EndPoint) { e.Name = "Activation-renamed" }, 1, models.ApplicationKeyReady},
		{"the same key typed again", func(e *models.EndPoint) { e.AppKey, e.AppKeyEdit = activationTestKey, models.KeyReplaced }, 1, models.ApplicationKeyReady},
		{"another application key", func(e *models.EndPoint) { e.AppKey, e.AppKeyEdit = activationOtherKey, models.KeyReplaced }, 2, models.ApplicationKeyReady},
		{"another network key", func(e *models.EndPoint) { e.NwkSnKey, e.NwkSnKeyEdit = activationOtherKey, models.KeyReplaced }, 3, models.ApplicationKeyReady},
		{"another way of attaching", func(e *models.EndPoint) { e.PreAttach = !e.PreAttach }, 4, models.ApplicationKeyReady},
		{"another direction", func(e *models.EndPoint) { e.Bidi = !e.Bidi }, 5, models.ApplicationKeyReady},
		{"the application key cleared", func(e *models.EndPoint) { e.AppKeyEdit = models.KeyCleared }, 6, models.ApplicationKeyNotSet},
		{"cleared again", func(e *models.EndPoint) { e.AppKeyEdit = models.KeyCleared }, 6, models.ApplicationKeyNotSet},
	}
	for _, step := range steps {
		endpoint := f.stored(t)
		step.edit(endpoint)
		require.NoError(t, f.endpoints.Update(ctx, endpoint), step.name)
		assert.Equal(t, step.setup, endpoint.SetupNumber, "returned after %s", step.name)
		stored := f.stored(t)
		assert.Equal(t, step.setup, stored.SetupNumber, step.name)
		assert.Equal(t, step.key, stored.ApplicationKeyStatus, step.name)
	}
}

// A save carries the whole endpoint as it was loaded; a key replaced since
// then must survive it.
func TestEndpointUpdate_NeverBringsBackAnOlderKey(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	renaming := f.stored(t)
	rekeying := f.stored(t)
	rekeying.AppKey, rekeying.AppKeyEdit = activationOtherKey, models.KeyReplaced
	require.NoError(t, f.endpoints.Update(ctx, rekeying))

	renaming.Name = "Activation-late-rename"
	require.NoError(t, f.endpoints.Update(ctx, renaming))

	stored := f.stored(t)
	assert.Equal(t, "Activation-late-rename", stored.Name)
	assert.Equal(t, activationOtherKey, stored.AppKey)
	assert.Equal(t, int64(2), stored.SetupNumber)
}

func TestEndpointRegistration_RepeatKeepsTheSetupNumber(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	registration := models.EndpointRegistrationParams{NwkKey: activationTestKey, PreAttach: f.endpoint.PreAttach, Bidi: f.endpoint.Bidi}
	require.NoError(t, f.endpoints.EndpointRegistrationUpdate(ctx, activationTestTenant, f.endpoint.ID, registration))
	assert.Equal(t, int64(1), f.stored(t).SetupNumber)

	registration.NwkKey = activationOtherKey
	require.NoError(t, f.endpoints.EndpointRegistrationUpdate(ctx, activationTestTenant, f.endpoint.ID, registration))
	stored := f.stored(t)
	assert.Equal(t, int64(2), stored.SetupNumber)
	assert.Equal(t, activationOtherKey, stored.NwkSnKey)
	assert.Equal(t, activationTestKey, stored.AppKey)
}

// The network key of a pre-attached endpoint is its session key: what an earlier join left behind must not outlive a
// new one. An endpoint that joins over the air keeps its session until it joins again.
func TestEndpointSetup_ANewNetworkKeyOfAPreAttachedEndpointEndsItsOldSession(t *testing.T) {
	rekey := func(e *models.EndPoint) { e.NwkSnKey, e.NwkSnKeyEdit = activationOtherKey, models.KeyReplaced }
	for _, c := range []struct {
		name      string
		preAttach bool
		edit      func(*models.EndPoint)
		ended     bool
	}{
		{"a new network key of a pre-attached endpoint", true, rekey, true},
		{"the same network key typed again", true, func(e *models.EndPoint) { e.NwkSnKey, e.NwkSnKeyEdit = activationTestKey, models.KeyReplaced }, false},
		{"another application key", true, func(e *models.EndPoint) { e.AppKey, e.AppKeyEdit = activationOtherKey, models.KeyReplaced }, false},
		{"a new network key of an endpoint that joins over the air", false, rekey, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newActivationFixture(t)
			ctx := testutil.TestContext()
			endpoint := f.stored(t)
			endpoint.PreAttach = c.preAttach
			require.NoError(t, f.endpoints.Update(ctx, endpoint))
			sessions := NewEndPointSessionRepository(f.db, testsupport.TestCipher(), logger.Get())
			now := time.Now()
			require.NoError(t, sessions.Create(ctx, &models.EndPointSession{
				EndPointID: f.endpoint.ID, TenantID: activationTestTenant, SessionID: "7e0c1a52-5b0e-4a55-9f0a-2f6f3f1f5296", SessionKey: activationTestKey,
				Status: "active", UplinkMode: "standard", StartedAt: now, LastActivityAt: now,
			}))

			const heard, proven = int64(900), int64(890)
			_, err := f.db.Exec(`UPDATE endpoints SET packet_cnt = $2, ep_status = 'attached' WHERE id = $1`, f.endpoint.ID, heard)
			require.NoError(t, err)
			_, err = f.db.Exec(`INSERT INTO application_packet_counters (endpoint_id, tenant_id, counter_kind, key_check, counter, packet_cnt, rx_time)
				VALUES ($1, $2, 'network', $3, $4, $4, 1)`, f.endpoint.ID, activationTestTenant, bytes.Repeat([]byte{7}, 32), proven)
			require.NoError(t, err)

			endpoint = f.stored(t)
			assert.True(t, endpoint.HasSession)
			c.edit(endpoint)
			require.NoError(t, f.endpoints.Update(ctx, endpoint))
			assert.Equal(t, !c.ended, endpoint.HasSession, "the saved endpoint tells whether it still has a session")
			assert.Equal(t, !c.ended, f.stored(t).HasSession)
			candidates, err := f.endpoints.ListStationCandidates(ctx, 0, false, 0, listingPageSize)
			require.NoError(t, err)
			for _, candidate := range candidates.Endpoints {
				if candidate.ID == f.endpoint.ID {
					assert.Equal(t, !c.ended, candidate.HasSession, "the list for base stations tells the same")
				}
			}
			assert.Contains(t, endpointIDs(candidates.Endpoints), f.endpoint.ID)

			_, err = sessions.GetActive(ctx, itoa(f.endpoint.ID))
			var known struct {
				Highest int64  `db:"packet_cnt"`
				Proven  *int64 `db:"counter"`
			}
			require.NoError(t, f.db.Get(&known, `SELECT e.packet_cnt, c.counter FROM endpoints e
				LEFT JOIN application_packet_counters c ON c.endpoint_id = e.id AND c.counter_kind = 'network' WHERE e.id = $1`, f.endpoint.ID))
			if c.ended {
				require.ErrorIs(t, err, storage.ErrNotFound)
				assert.Zero(t, known.Highest, "the new key starts a new count")
				assert.Nil(t, known.Proven, "a number proved under the old key says nothing about the new one")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, heard, known.Highest)
			require.NotNil(t, known.Proven)
			assert.Equal(t, proven, *known.Proven)
		})
	}
}

func TestActivation_OnlyApprovedAndDrained(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	id := f.endpoint.ID

	_, err := f.activations.Activate(ctx, activationTestTenant, id)
	require.ErrorIs(t, err, storage.ErrEndpointNotDraining)

	stale := f.approval(t)
	stale.SetupNumber++
	require.ErrorIs(t, f.activations.StartDraining(ctx, stale), storage.ErrActivationStale)
	assert.Equal(t, models.RulesPrevious, f.stored(t).RulesStatus)

	approval := f.approval(t)
	corrected := true
	approval.CorrectedPreAttach = &corrected
	require.NoError(t, f.activations.StartDraining(ctx, approval))
	require.NoError(t, f.activations.StartDraining(ctx, approval), "a repeated step changes nothing")
	draining := f.stored(t)
	assert.Equal(t, models.RulesDraining, draining.RulesStatus)
	assert.False(t, draining.PreAttach, "nothing is corrected while draining")

	draining.AppKey, draining.AppKeyEdit = activationOtherKey, models.KeyReplaced
	require.ErrorIs(t, f.endpoints.Update(ctx, draining), storage.ErrEndpointDraining)
	renamed := f.stored(t)
	renamed.Name = "Activation-draining"
	require.NoError(t, f.endpoints.Update(ctx, renamed), "an edit that leaves the setup alone goes on")

	f.queueDownlink(t, "queued")
	open, err := f.activations.Activate(ctx, activationTestTenant, id)
	require.NoError(t, err)
	assert.Equal(t, []models.ActivationBlocker{models.ActivationBlockedByStationDownlink}, open)
	held := f.stored(t)
	assert.Equal(t, models.RulesDraining, held.RulesStatus)
	assert.False(t, held.PreAttach, "a refused switch corrects nothing")

	_, err = f.db.Exec(`UPDATE downlink_queue SET status = 'revoked' WHERE ep_eui = $1`, f.endpoint.EUI[:])
	require.NoError(t, err)
	for range 2 {
		open, err = f.activations.Activate(ctx, activationTestTenant, id)
		require.NoError(t, err)
		assert.Empty(t, open)
	}
	active := f.stored(t)
	assert.Equal(t, models.RulesActive, active.RulesStatus)
	assert.True(t, active.PreAttach, "the correction comes with the switch")
	assert.Equal(t, int64(1), active.SetupNumber, "a corrected record is no new setup")
	recorded, err := f.activations.Approval(ctx, activationTestTenant, id)
	require.NoError(t, err)
	assert.Equal(t, activationApprover, recorded.ApprovedBy)
	assert.NotNil(t, recorded.ActivatedAt)

	require.ErrorIs(t, f.activations.CancelDraining(ctx, activationTestTenant, id), storage.ErrEndpointActive)
}

func TestActivation_CancelReturnsToThePreviousRules(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	require.NoError(t, f.activations.StartDraining(ctx, f.approval(t)))
	require.NoError(t, f.activations.CancelDraining(ctx, activationTestTenant, f.endpoint.ID))
	require.NoError(t, f.activations.CancelDraining(ctx, activationTestTenant, f.endpoint.ID))
	assert.Equal(t, models.RulesPrevious, f.stored(t).RulesStatus)
	_, err := f.activations.Approval(ctx, activationTestTenant, f.endpoint.ID)
	require.ErrorIs(t, err, storage.ErrNotFound)
}

func TestActivation_RefusesAnotherTenant(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	foreign := f.approval(t)
	foreign.TenantID++
	require.ErrorIs(t, f.activations.StartDraining(ctx, foreign), storage.ErrNotFound)
	_, err := f.activations.Activate(ctx, foreign.TenantID, f.endpoint.ID)
	require.ErrorIs(t, err, storage.ErrNotFound)
	assert.Equal(t, models.RulesPrevious, f.stored(t).RulesStatus)
}

// The switch waits for whoever holds the endpoint row and decides on what they left.
func TestActivation_WaitsForAReservationInProgress(t *testing.T) {
	f := newActivationFixture(t)
	ctx, cancel := context.WithTimeout(testutil.TestContext(), reservationTestTimeout)
	defer cancel()
	require.NoError(t, f.activations.StartDraining(ctx, f.approval(t)))

	tx, err := f.db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	_, err = lockEndpointSetup(ctx, tx, testsupport.TestCipher(), activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)

	type outcome struct {
		open []models.ActivationBlocker
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		open, err := f.activations.Activate(ctx, activationTestTenant, f.endpoint.ID)
		done <- outcome{open, err}
	}()
	require.Eventually(t, func() bool {
		var waiting int
		return f.db.Get(&waiting, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) == nil && waiting > 0
	}, reservationWaitLimit, reservationPollEvery, "the switch waits for the row")
	_, err = tx.Exec(`INSERT INTO downlink_queue (ep_eui, tenant_id, organization_id, payload, status, earliest_at, latest_at)
		VALUES ($1, $2, gen_random_uuid(), '\x01', 'reserved', now(), now() + interval '1 hour')`, f.endpoint.EUI[:], activationTestTenant)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())

	result := <-done
	require.NoError(t, result.err)
	assert.Equal(t, []models.ActivationBlocker{models.ActivationBlockedByStationDownlink}, result.open)
	assert.Equal(t, models.RulesDraining, f.stored(t).RulesStatus)
}

func TestActivation_AnUncertainTransmissionKeepsTheEndpointOnItsRules(t *testing.T) {
	f := newActivationFixture(t)
	f.activations.UseKeyNaming(numbersNaming)
	ctx := testutil.TestContext()
	require.NoError(t, f.activations.StartDraining(ctx, f.approval(t)))

	var downlinkID int64
	require.NoError(t, f.db.Get(&downlinkID, `INSERT INTO downlink_queue (ep_eui, tenant_id, organization_id, payload, status, earliest_at, latest_at)
		VALUES ($1, $2, gen_random_uuid(), '\x01', 'transmitted', now(), now() + interval '1 hour') RETURNING id`, f.endpoint.EUI[:], activationTestTenant))
	_, err := f.db.Exec(`INSERT INTO downlink_transmissions
		(tenant_id, downlink_id, attempt, endpoint_id, setup_number, session_number, format, crypto_mode, payload, status)
		VALUES ($1, $2, 1, $3, 1, 0, 0, 0, '\x01', 'handed_over')`, activationTestTenant, downlinkID, f.endpoint.ID)
	require.NoError(t, err)

	open, err := f.activations.Activate(ctx, activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)
	assert.Equal(t, []models.ActivationBlocker{models.ActivationBlockedByUncertainTransmission}, open)

	_, err = f.db.Exec(`UPDATE downlink_transmissions SET status = 'settled' WHERE downlink_id = $1`, downlinkID)
	require.NoError(t, err)
	open, err = f.activations.Activate(ctx, activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)
	assert.Empty(t, open)
}

// An endpoint recorded as joining over the air but served today by its stored key would fall silent with the switch.
func TestActivation_NamesAnEndpointThatWouldFallSilent(t *testing.T) {
	const attached = `UPDATE endpoints SET ep_status = 'attached' WHERE id = $1`
	missingJoin := []models.ActivationBlocker{models.ActivationBlockedByMissingJoin}
	corrected := true
	for _, tt := range []struct {
		name    string
		prepare []string
		correct *bool
		want    []models.ActivationBlocker
	}{
		{"served without a join", []string{attached}, nil, missingJoin},
		{"approved as pre-attached", []string{attached}, &corrected, nil},
		{"joined", []string{attached, `INSERT INTO endpoint_sessions (endpoint_id, tenant_id, session_id, attach_cnt, status, session_key)
			SELECT id, tenant_id, gen_random_uuid(), 1, 'active', decode(repeat('01', 16), 'hex') FROM endpoints WHERE id = $1`}, nil, nil},
		{"joined once, the session has ended", []string{attached, `INSERT INTO endpoint_sessions (endpoint_id, tenant_id, session_id, attach_cnt, status, session_key)
			SELECT id, tenant_id, gen_random_uuid(), 1, 'expired', decode(repeat('01', 16), 'hex') FROM endpoints WHERE id = $1`}, nil, missingJoin},
		{"not attached yet", nil, nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newActivationFixture(t)
			ctx := testutil.TestContext()
			for _, statement := range tt.prepare {
				_, err := f.db.Exec(statement, f.endpoint.ID)
				require.NoError(t, err)
			}
			approval := f.approval(t)
			approval.CorrectedPreAttach = tt.correct
			require.NoError(t, f.activations.StartDraining(ctx, approval))

			open, err := f.activations.Activate(ctx, activationTestTenant, f.endpoint.ID)
			require.NoError(t, err)
			assert.Equal(t, tt.want, open)
			want := models.RulesActive
			if len(tt.want) > 0 {
				want = models.RulesDraining
			}
			assert.Equal(t, want, f.stored(t).RulesStatus)
		})
	}
}

func TestEndpointRead_CarriesTheApprovedPolicy(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	assert.Nil(t, f.stored(t).UnprotectedPolicy, "no decision before an approval")

	approval := f.approval(t)
	deliver := models.UnprotectedDeliver
	approval.UnprotectedPolicy = &deliver
	require.NoError(t, f.activations.StartDraining(ctx, approval))

	read := f.stored(t)
	require.NotNil(t, read.UnprotectedPolicy)
	assert.Equal(t, models.UnprotectedDeliver, *read.UnprotectedPolicy)
	listed, err := f.endpoints.ListByTenantPaginated(ctx, activationTestTenant, 10, 0)
	require.NoError(t, err)
	require.NotEmpty(t, listed)
	require.NotNil(t, listed[0].UnprotectedPolicy, "the list carries it too")
}

func switchedWithQueuedCommand(t *testing.T, sourceType, status string) (*activationFixture, models.KeyFingerprint) {
	t.Helper()
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	fingerprint := models.KeyFingerprint(make([]byte, 32))
	f.activations.UseKeyNaming(KeyNaming{Check: func([]byte) []byte { return nil }, Fingerprint: func([]byte, uint64) []byte { return fingerprint }})
	_, err := f.db.Exec(`INSERT INTO downlink_queue (ep_eui, tenant_id, organization_id, payload, status, source_type, earliest_at, latest_at)
		VALUES ($1, $2, gen_random_uuid(), '\x01', $4, $3, now(), now() + interval '1 hour')`, f.endpoint.EUI[:], activationTestTenant, sourceType, status)
	require.NoError(t, err)
	require.NoError(t, f.activations.StartDraining(ctx, f.approval(t)))
	open, err := f.activations.Activate(ctx, activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)
	require.Empty(t, open)
	return f, fingerprint
}

func TestActivation_ADownlinkCounterOfAKeyWhoseCommandsWereSentStartsClosed(t *testing.T) {
	f, fingerprint := switchedWithQueuedCommand(t, "application_center", "transmitted")
	counters := NewApplicationKeyCounterRepository(f.db)
	_, _, err := counters.Reserve(testutil.TestContext(), fingerprint, models.CounterDownlink)
	assert.ErrorIs(t, err, storage.ErrCounterUnproven)
}

func TestActivation_ADownlinkCounterOfAKeyWhoseCommandsNeverLeftTheQueueStartsEmpty(t *testing.T) {
	f, fingerprint := switchedWithQueuedCommand(t, "kilocenter", "revoked")
	counters := NewApplicationKeyCounterRepository(f.db)
	number, _, err := counters.Reserve(testutil.TestContext(), fingerprint, models.CounterDownlink)
	require.NoError(t, err)
	assert.Equal(t, uint32(0), number, "a counter nobody used hands out its first number")
}

// Any company's station can hold a command; one that has none, or whose command has its result, is not named.
func TestActivation_NamesTheStationsWhoseAnswerIsOpen(t *testing.T) {
	f := newActivationFixture(t)
	first, second, finished := models.EUI{7: 0x01}, models.EUI{7: 0x02}, models.EUI{7: 0x03}
	hold := func(station *models.EUI, status string) {
		var stored []byte
		if station != nil {
			stored = station[:]
		}
		_, err := f.db.Exec(`INSERT INTO downlink_queue (ep_eui, tenant_id, organization_id, payload, status, bs_eui, earliest_at, latest_at)
			VALUES ($1, $2, gen_random_uuid(), '\x01', $3, $4, now(), now() + interval '1 hour')`, f.endpoint.EUI[:], activationTestTenant, status, stored)
		require.NoError(t, err)
	}
	hold(&second, "revoking")
	hold(&first, "queued")
	hold(&first, "reserved")
	hold(&finished, "transmitted")
	hold(nil, "pending")

	holders, err := f.activations.StationsHoldingCommands(testutil.TestContext(), activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)
	assert.Equal(t, []models.EUI{first, second}, holders)

	others, err := f.activations.StationsHoldingCommands(testutil.TestContext(), activationTestTenant+1, f.endpoint.ID)
	require.NoError(t, err)
	assert.Empty(t, others)
}
