package receiving

import (
	"crypto/sha256"
	"encoding/binary"
	"strconv"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/postgres"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/testsupport"
	pkgtestutil "github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	settleTenant = int64(7411)
	settleEpEui  = uint64(0x70B3D56770117411)
	settleWindow = int64(11)
)

type settleFixture struct {
	db         *sqlx.DB
	clock      *pkgtestutil.FakeClock
	store      *postgres.UplinkTransmissionStore
	endpointID int64
	station    uint64
	session    int64
}

func newSettleFixture(t *testing.T) *settleFixture {
	t.Helper()
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	db, cleanup := testsupport.SetupPostgresContainer(t)
	t.Cleanup(cleanup)
	_, err := db.Exec(`INSERT INTO tenants (id, name, description, status, created_at, updated_at) VALUES ($1, 'settle', 'settle', 'active', NOW(), NOW())`, settleTenant)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO endpoints (tenant_id, owner_tenant_id, ep_eui, name) VALUES ($1, $1, $2, 'settle')`, settleTenant, mioty.EUI64Bytes(settleEpEui))
	require.NoError(t, err)
	f := &settleFixture{db: db, station: 0x70B3D59CD0007411, clock: testutil.NewFakeClock(time.Now())}
	require.NoError(t, db.Get(&f.endpointID, `SELECT id FROM endpoints WHERE tenant_id = $1`, settleTenant))
	var stationID int64
	require.NoError(t, db.Get(&stationID, `INSERT INTO basestations (bs_eui, name, tenant_id, connection_type, service_center_url)
		VALUES ($1, 'bs', $2, 'bssci', 'kilocenter.local:5000') RETURNING id`, mioty.EUI64Bytes(f.station), settleTenant))
	require.NoError(t, db.Get(&f.session, `INSERT INTO basestation_sessions (basestation_id, tenant_id) VALUES ($1, $2) RETURNING id`, stationID, settleTenant))
	f.store = postgres.NewUplinkTransmissionStore(db, f.clock, logger.NewNop(), models.ArrivalOrder{})
	f.store.UseCounterFingerprint(testCounterFingerprint)
	return f
}

func (f *settleFixture) hear(t *testing.T, opID int64, number uint32, data string, acknowledges bool) {
	t.Helper()
	f.hearChecked(t, opID, number, data, acknowledges, models.CheckValidSignature)
}

func (f *settleFixture) hearChecked(t *testing.T, opID int64, number uint32, data string, acknowledges bool, check models.CheckStatus) {
	t.Helper()
	_, err := f.store.Arrive(testutil.TestContext(), &models.UplinkCopy{
		Key:              models.TransmissionKey{TenantID: settleTenant, EndpointID: f.endpointID, SetupNumber: 1, PacketCnt: number},
		StationSessionID: f.session, IsOwnStation: true, Check: check,
		Message: &mioty.ULDataMessage{
			CommandType: mioty.CmdULData, OpId: opID, EpEui: settleEpEui, BsEui: f.station, TenantID: settleTenant,
			RxTime: f.clock.Now().UnixNano(), PacketCnt: number, UserData: []byte(data), DlAck: acknowledges,
		},
	}, nil)
	require.NoError(t, err)
}

func (f *settleFixture) decide(t *testing.T) {
	t.Helper()
	f.clock.Advance(mioty.TransmissionCollectionInterval + time.Millisecond)
	_, err := f.store.SettleNext(testutil.TestContext(), NewSettler([]models.DeliveryChannel{models.DeliveryChannelMQTT}), []models.DeliveryChannel{models.DeliveryChannelMQTTDownlinkAck})
	require.NoError(t, err)
}

func (f *settleFixture) count(t *testing.T, query string) int {
	t.Helper()
	var n int
	require.NoError(t, f.db.Get(&n, query))
	return n
}

func TestNumberZeroIsAcceptedOnceInASession(t *testing.T) {
	f := newSettleFixture(t)

	f.hear(t, 1, 0, "aa", false)
	f.decide(t)
	f.hear(t, 2, 0, "bb", false)
	f.decide(t)

	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages`), "a second reading under the used zero is no reading")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE is_accepted`))
}

func TestNumberTwelveIsAcceptedWhileElevenIsMissingAndElevenStillArrives(t *testing.T) {
	f := newSettleFixture(t)

	f.hear(t, 1, 12, "aa", false)
	f.decide(t)
	f.hear(t, 2, 11, "bb", false)
	f.decide(t)

	assert.Equal(t, 2, f.count(t, `SELECT count(*) FROM messages`), "an unused number below the highest is still accepted")
}

func TestAnUnknownHistoryHoldsEveryProtectedReading(t *testing.T) {
	f := newSettleFixture(t)
	_, err := f.db.Exec(`INSERT INTO packet_counter_states (tenant_id, endpoint_id, counter_kind, setup_number, session_number, key_check, history_status, updated_at)
		VALUES ($1, $2, 'network', 1, 0, '\x', 'unknown', NOW())`, settleTenant, f.endpointID)
	require.NoError(t, err)

	f.hear(t, 1, 12, "aa", false)
	f.decide(t)

	assert.Zero(t, f.count(t, `SELECT count(*) FROM messages`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_candidates WHERE withheld_reason = '`+mioty.WithheldHistoryUnknown+`'`))
}

func (f *settleFixture) command(t *testing.T, window int64) {
	t.Helper()
	_, err := f.db.Exec(`INSERT INTO downlink_queue (que_id, ep_eui, tenant_id, organization_id, payload, status, priority, transmission_packet_cnt, transmitted_at, earliest_at, latest_at)
		VALUES (900, $1, $2, gen_random_uuid(), '\x01', 'transmitted', 0, $3, NOW(), NULL, NULL)`, mioty.EUI64Bytes(settleEpEui), settleTenant, window)
	require.NoError(t, err)
}

func TestTheAcknowledgmentMatrix(t *testing.T) {
	cases := []struct {
		name          string
		flag          bool
		number        uint32
		commandWindow int64
		otherSession  bool
		wantAcked     bool
		wantKept      bool
	}{
		{"flag, command sent in the window before", true, 12, settleWindow, false, true, false},
		{"no flag", false, 12, settleWindow, false, false, false},
		{"flag, command not sent yet", true, 12, -1, false, false, true},
		{"flag, number zero has no window before", true, 0, settleWindow, false, false, false},
		{"flag, command sent in another window", true, 12, 5, false, false, true},
		{"flag, reading of another session", true, 12, settleWindow, true, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSettleFixture(t)
			if c.commandWindow >= 0 {
				f.command(t, c.commandWindow)
			}
			f.hear(t, 1, c.number, "aa", c.flag)
			if c.otherSession {
				_, err := f.db.Exec(`UPDATE endpoints SET session_number = session_number + 1 WHERE id = $1`, f.endpointID)
				require.NoError(t, err)
			}

			f.decide(t)

			assert.Equal(t, c.wantAcked, f.count(t, `SELECT count(*) FROM downlink_queue WHERE endpoint_acked_at IS NOT NULL`) == 1)
			assert.Equal(t, c.wantKept, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE ack_channels IS NOT NULL`) == 1)
		})
	}
}

func (f *settleFixture) hearRelayed(t *testing.T, opID int64, number uint32, data string, check models.CheckStatus) {
	t.Helper()
	_, err := f.store.Arrive(testutil.TestContext(), &models.UplinkCopy{
		Key:   models.TransmissionKey{TenantID: settleTenant, EndpointID: f.endpointID, SetupNumber: 1, PacketCnt: number},
		Check: check,
		Message: &mioty.ULDataMessage{
			CommandType: mioty.CmdULData, OpId: opID, EpEui: settleEpEui, BsEui: f.station + 1, TenantID: settleTenant,
			RxTime: f.clock.Now().UnixNano(), PacketCnt: number, UserData: []byte(data),
		},
	}, nil)
	require.NoError(t, err)
}

func TestARelayedUnprotectedCopyOfAnEndpointThatWithholdsGivesNoValues(t *testing.T) {
	f := newSettleFixture(t)
	_, err := f.db.Exec(`INSERT INTO endpoint_activations (endpoint_id, tenant_id, setup_number, session_number, unprotected_policy, approved_by, approved_at)
		VALUES ($1, $2, 1, 0, 'withhold', 'test', NOW())`, f.endpointID, settleTenant)
	require.NoError(t, err)

	f.hearRelayed(t, 1, 12, "aa", models.CheckUnsigned)
	f.decide(t)

	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages WHERE octet_length(user_data) = 0 AND decode_status = '`+mioty.DecodeStatusFailed+`'`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_candidates WHERE withheld_reason = '`+mioty.WithheldUnprotected+`'`))
}

func TestARelayedProtectedCopyIsAReadingLikeADirectOne(t *testing.T) {
	f := newSettleFixture(t)

	f.hearRelayed(t, 1, 12, "aa", models.CheckValidSignature)
	f.decide(t)

	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages`))
}

func TestAnOpenReadingTheJoinDidNotWaitForIsKeptUnresolvedAndVisible(t *testing.T) {
	f := newSettleFixture(t)
	f.hearChecked(t, 1, 12, "aa", false, models.CheckUnsigned)
	_, err := f.db.Exec(`UPDATE endpoints SET session_number = session_number + 1 WHERE id = $1`, f.endpointID)
	require.NoError(t, err)

	f.decide(t)

	assert.Zero(t, f.count(t, `SELECT count(*) FROM messages`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE status = 'unresolved'`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_candidates WHERE withheld_reason IS NOT NULL`))
}

func TestAReadingDecidedBeforeTheJoinIsDeliveredOnce(t *testing.T) {
	f := newSettleFixture(t)
	f.hear(t, 1, 12, "aa", false)
	f.decide(t)

	_, err := f.db.Exec(`UPDATE endpoints SET session_number = session_number + 1 WHERE id = $1`, f.endpointID)
	require.NoError(t, err)
	f.decide(t)

	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages`))
}

func testCounterFingerprint(keyCheck []byte, eui uint64) []byte {
	sum := sha256.Sum256(binary.BigEndian.AppendUint64(append([]byte(nil), keyCheck...), eui))
	return sum[:]
}

var settleKeyCheck = []byte("application key check value 0001")

func (f *settleFixture) hearCounted(t *testing.T, opID int64, number, applicationCounter uint32) {
	t.Helper()
	counter := applicationCounter
	_, err := f.store.Arrive(testutil.TestContext(), &models.UplinkCopy{
		Key:              models.TransmissionKey{TenantID: settleTenant, EndpointID: f.endpointID, SetupNumber: 1, PacketCnt: number},
		StationSessionID: f.session, IsOwnStation: true, Check: models.CheckValidSignature,
		ApplicationCounter: &counter, ApplicationKeyCheck: settleKeyCheck,
		Message: &mioty.ULDataMessage{
			CommandType: mioty.CmdULData, OpId: opID, EpEui: settleEpEui, BsEui: f.station, TenantID: settleTenant,
			RxTime: f.clock.Now().UnixNano(), PacketCnt: number, UserData: []byte("aa"),
		},
	}, nil)
	require.NoError(t, err)
}

func (f *settleFixture) lastApplicationNumber(t *testing.T) int {
	t.Helper()
	return f.count(t, `SELECT last_number FROM application_key_counters WHERE direction = 'uplink'`)
}

func TestTheApplicationCounterIsKeptUnderTheKeyAndRefusesABelowNumber(t *testing.T) {
	f := newSettleFixture(t)

	f.hearCounted(t, 1, 12, 5)
	f.decide(t)
	f.hearCounted(t, 2, 13, 5)
	f.decide(t)
	f.hearCounted(t, 3, 14, 6)
	f.decide(t)

	assert.Equal(t, 2, f.count(t, `SELECT count(*) FROM messages`), "the repeated application number is no reading")
	assert.Equal(t, 6, f.lastApplicationNumber(t))
	assert.Zero(t, f.count(t, `SELECT count(*) FROM packet_counter_states WHERE counter_kind <> 'network'`))
}

func TestTheApplicationCounterSurvivesTheRemovalOfTheEndpoint(t *testing.T) {
	f := newSettleFixture(t)
	f.hearCounted(t, 1, 12, 5)
	f.decide(t)
	_, err := f.db.Exec(`DELETE FROM endpoints WHERE id = $1`, f.endpointID)
	require.NoError(t, err)
	_, err = f.db.Exec(`INSERT INTO endpoints (tenant_id, owner_tenant_id, ep_eui, name) VALUES ($1, $1, $2, 'again')`, settleTenant, mioty.EUI64Bytes(settleEpEui))
	require.NoError(t, err)
	require.NoError(t, f.db.Get(&f.endpointID, `SELECT id FROM endpoints WHERE tenant_id = $1`, settleTenant))

	f.hearCounted(t, 2, 12, 5)
	f.decide(t)
	f.hearCounted(t, 3, 13, 7)
	f.decide(t)

	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions t WHERE t.endpoint_id = `+strconv.FormatInt(f.endpointID, 10)+` AND t.is_accepted`), "only the number above the old record is a reading")
	assert.Equal(t, 7, f.lastApplicationNumber(t))
}

func TestAnApplicationKeyWithAnUnknownCounterHoldsItsReadings(t *testing.T) {
	f := newSettleFixture(t)
	_, err := f.db.Exec(`INSERT INTO application_key_counters (key_fingerprint, direction, last_number, status) VALUES ($1, 'uplink', 0, 'unproven')`,
		testCounterFingerprint(settleKeyCheck, settleEpEui))
	require.NoError(t, err)

	f.hearCounted(t, 1, 12, 5)
	f.decide(t)

	assert.Zero(t, f.count(t, `SELECT count(*) FROM messages`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_candidates WHERE withheld_reason = '`+mioty.WithheldHistoryUnknown+`'`))
}
