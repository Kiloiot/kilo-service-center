package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

func (f *activationFixture) drain(t *testing.T) {
	t.Helper()
	require.NoError(t, f.activations.StartDraining(testutil.TestContext(), f.approval(t)))
}

func TestActivation_AnOpenReadingKeepsTheEndpointOnItsRules(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	f.drain(t)
	_, err := f.db.Exec(`INSERT INTO uplink_transmissions (reading_id, tenant_id, endpoint_id, ep_eui, setup_number, session_number, packet_cnt, first_arrival_at, decide_at)
		VALUES (gen_random_uuid(), $1, $2, (SELECT ep_eui FROM endpoints WHERE id = $2), 1, 0, 5, now(), now())`, activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)

	open, err := f.activations.Activate(ctx, activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)
	assert.Equal(t, []models.ActivationBlocker{models.ActivationBlockedByOpenReading}, open)
	assert.Equal(t, models.RulesDraining, f.stored(t).RulesStatus)

	_, err = f.db.Exec(`UPDATE uplink_transmissions SET status = 'settled', settled_at = now() WHERE endpoint_id = $1`, f.endpoint.ID)
	require.NoError(t, err)
	open, err = f.activations.Activate(ctx, activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)
	assert.Empty(t, open)
}

func TestActivation_AnEndpointHeardBeforeWithoutAKnownCounterBlocks(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	f.drain(t)
	_, err := f.db.Exec(`UPDATE endpoints SET last_seen_at = now(), packet_cnt = 0 WHERE id = $1`, f.endpoint.ID)
	require.NoError(t, err)

	open, err := f.activations.Activate(ctx, activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)
	assert.Equal(t, []models.ActivationBlocker{models.ActivationBlockedByUnknownCounters}, open)

	_, err = f.db.Exec(`UPDATE endpoints SET packet_cnt = 41 WHERE id = $1`, f.endpoint.ID)
	require.NoError(t, err)
	open, err = f.activations.Activate(ctx, activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)
	assert.Empty(t, open)
}

func TestActivation_TheSwitchCopiesTheKnownCounters(t *testing.T) {
	f := newActivationFixture(t)
	ctx := testutil.TestContext()
	key := bytes.Repeat([]byte{7}, 32)
	f.activations.UseKeyNaming(KeyNaming{Check: func(key []byte) []byte { return key }, Fingerprint: testCounterFingerprint})
	_, err := f.db.Exec(`UPDATE endpoints SET last_seen_at = now(), packet_cnt = 41, session_number = 3 WHERE id = $1`, f.endpoint.ID)
	require.NoError(t, err)
	f.drain(t)
	_, err = f.db.Exec(`INSERT INTO application_packet_counters (endpoint_id, tenant_id, counter_kind, key_check, counter, packet_cnt, rx_time)
		VALUES ($1, $2, 'application', $3, 900, 41, 1)`, f.endpoint.ID, activationTestTenant, key)
	require.NoError(t, err)

	open, err := f.activations.Activate(ctx, activationTestTenant, f.endpoint.ID)
	require.NoError(t, err)
	require.Empty(t, open)

	var network struct {
		History string `db:"history_status"`
		Highest int64  `db:"highest_counter"`
		Floor   int64  `db:"floor_counter"`
		Session int64  `db:"session_number"`
	}
	const read = `SELECT history_status, highest_counter, floor_counter, session_number FROM packet_counter_states
		WHERE endpoint_id = $1 AND counter_kind = $2`
	require.NoError(t, f.db.Get(&network, read, f.endpoint.ID, "network"))
	var carried int64
	require.NoError(t, f.db.Get(&carried, `SELECT last_number FROM application_key_counters WHERE key_fingerprint = $1 AND direction = 'uplink'`,
		testCounterFingerprint(key, f.endpoint.EUI.ToUint64())))
	assert.Equal(t, "known", network.History)
	assert.Equal(t, int64(41), network.Floor)
	assert.Equal(t, int64(3), network.Session)
	assert.Equal(t, int64(900), carried, "the highest application number moves to the counter of its key")
}

// Any base station can name any number; the one a signature proved in this session is what the endpoint really used.
func TestActivation_ANumberASignatureProvedOutranksTheHighestNumberHeard(t *testing.T) {
	const heard, proven = int64(4_000_000_000), int64(41)
	for _, c := range []struct {
		name    string
		session string
		floor   int64
	}{
		{"proven in the session in force", "now() - interval '1 hour'", proven},
		{"proven in an earlier session", "now() + interval '1 hour'", heard},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newActivationFixture(t)
			_, err := f.db.Exec(`UPDATE endpoints SET last_seen_at = now(), packet_cnt = $2 WHERE id = $1`, f.endpoint.ID, heard)
			require.NoError(t, err)
			_, err = f.db.Exec(`INSERT INTO application_packet_counters (endpoint_id, tenant_id, counter_kind, key_check, counter, packet_cnt, rx_time)
				VALUES ($1, $2, 'network', $3, $4, $4, 1)`, f.endpoint.ID, activationTestTenant, bytes.Repeat([]byte{7}, 32), proven)
			require.NoError(t, err)
			_, err = f.db.Exec(`INSERT INTO endpoint_sessions (endpoint_id, tenant_id, session_id, attach_cnt, status, started_at, last_activity_at)
				VALUES ($1, $2, gen_random_uuid(), 1, 'active', `+c.session+`, now())`, f.endpoint.ID, activationTestTenant)
			require.NoError(t, err)
			unproven, err := f.activations.PacketNumberUnproven(testutil.TestContext(), activationTestTenant, f.endpoint.ID)
			require.NoError(t, err)
			assert.Equal(t, c.floor == heard, unproven, "the assessment names a number nobody proved")
			f.drain(t)

			open, err := f.activations.Activate(testutil.TestContext(), activationTestTenant, f.endpoint.ID)
			require.NoError(t, err)
			require.Empty(t, open)

			var floor int64
			require.NoError(t, f.db.Get(&floor, `SELECT floor_counter FROM packet_counter_states WHERE endpoint_id = $1 AND counter_kind = 'network'`, f.endpoint.ID))
			assert.Equal(t, c.floor, floor)
		})
	}
}

func testCounterFingerprint(keyCheck []byte, eui uint64) []byte {
	sum := sha256.Sum256(append(append([]byte(nil), keyCheck...), byte(eui), byte(eui>>8), byte(eui>>16), byte(eui>>24)))
	return sum[:]
}

// A reading read under the previous rules may commit after the switch: its number must be used up on the new rules
// too, or a late copy from another station would become a second reading.
func TestActivation_AReadingThatEndsAfterTheSwitchUsesUpItsNumber(t *testing.T) {
	f := newActivationFixture(t)
	ctx, cancel := context.WithTimeout(testutil.TestContext(), reservationTestTimeout)
	defer cancel()
	const heardBefore, finishing = 41, 42
	_, err := f.db.Exec(`UPDATE endpoints SET last_seen_at = now(), packet_cnt = $2 WHERE id = $1`, f.endpoint.ID, heardBefore)
	require.NoError(t, err)
	f.drain(t)

	holder, err := f.db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = holder.Rollback() }()
	_, err = holder.ExecContext(ctx, `SELECT 1 FROM endpoints WHERE id = $1 FOR UPDATE`, f.endpoint.ID)
	require.NoError(t, err)
	waiting := func(writers int) func() bool {
		return func() bool {
			var count int
			return f.db.Get(&count, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) == nil && count == writers
		}
	}

	switched, stored := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := f.activations.Activate(ctx, activationTestTenant, f.endpoint.ID)
		switched <- err
	}()
	require.Eventually(t, waiting(1), reservationWaitLimit, reservationPollEvery)
	reading := uplinkRequest(activationTestTenant, mioty.EUI64FromBytes(f.endpoint.EUI[:]), 0x70B3D59CD0000001, finishing, []byte{1})
	go func() {
		_, err := NewUplinkStore(f.db, clock.SystemClock{}, logger.Get()).Persist(ctx, reading)
		stored <- err
	}()
	require.Eventually(t, waiting(2), reservationWaitLimit, reservationPollEvery)
	require.NoError(t, holder.Commit())
	require.NoError(t, <-switched)
	require.NoError(t, <-stored)

	require.Equal(t, models.RulesActive, f.stored(t).RulesStatus)
	var counter struct {
		Highest int64 `db:"highest_counter"`
		Floor   int64 `db:"floor_counter"`
	}
	require.NoError(t, f.db.Get(&counter, `SELECT highest_counter, floor_counter FROM packet_counter_states
		WHERE endpoint_id = $1 AND counter_kind = 'network'`, f.endpoint.ID))
	assert.Equal(t, int64(finishing), counter.Highest)
	assert.Equal(t, int64(finishing), counter.Floor)
}
