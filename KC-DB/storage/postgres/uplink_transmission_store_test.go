package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	transmissionTenant = int64(661)
	transmissionEpEui  = uint64(0x70B3D56770116611)
)

type joinOpen struct{}

func (joinOpen) Match(c *models.ArrivalContext) models.ArrivalMatch {
	if c.Answer != nil {
		return models.ArrivalMatch{Kind: models.ArrivalRetry, ReadingID: c.Answer.ReadingID}
	}
	for i := range c.Transmissions {
		if c.Transmissions[i].Status == models.TransmissionOpen {
			return models.ArrivalMatch{Kind: models.ArrivalJoined, Transmission: &c.Transmissions[i]}
		}
	}
	if len(c.Transmissions) > 0 {
		return models.ArrivalMatch{Kind: models.ArrivalRepeat}
	}
	return models.ArrivalMatch{Kind: models.ArrivalNew}
}

type firstCandidate struct{}

func (firstCandidate) Decide(in *models.SettlementInput) (*models.SettlementPlan, error) {
	plan := &models.SettlementPlan{Status: models.TransmissionSettled, WinnerID: in.Candidates[0].ID, HasValues: true,
		Uses: []models.CounterUse{{Kind: models.PacketCounterNetwork, Counter: uint32(in.Transmission.PacketCnt)}}, Channels: []models.DeliveryChannel{models.DeliveryChannelMQTT}}
	return plan, nil
}

type transmissionFixture struct {
	db         *sqlx.DB
	clock      *testutil.FakeClock
	store      *UplinkTransmissionStore
	endpointID int64
	sessions   [2]int64
	stations   [2]uint64
}

func newTransmissionFixture(t *testing.T) *transmissionFixture {
	t.Helper()
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	db, cleanup := SetupPostgresContainer(t)
	t.Cleanup(cleanup)
	createTestTenant(t, db, transmissionTenant, "TransmissionTenant")
	seedUplinkEndpoint(t, db, transmissionTenant, transmissionEpEui)
	f := &transmissionFixture{db: db, stations: [2]uint64{0x70B3D59CD0006611, 0x70B3D59CD0006612}}
	require.NoError(t, db.Get(&f.endpointID, `SELECT id FROM endpoints WHERE tenant_id = $1`, transmissionTenant))
	for i, eui := range f.stations {
		var stationID int64
		require.NoError(t, db.Get(&stationID, `INSERT INTO basestations (bs_eui, name, tenant_id, connection_type, service_center_url)
			VALUES ($1, $2, $3, 'bssci', 'kilocenter.local:5000') RETURNING id`, mioty.EUI64Bytes(eui), "bs", transmissionTenant))
		require.NoError(t, db.Get(&f.sessions[i], `INSERT INTO basestation_sessions (basestation_id, tenant_id) VALUES ($1, $2) RETURNING id`, stationID, transmissionTenant))
	}
	f.clock = testutil.NewFakeClock(time.Now())
	f.store = NewUplinkTransmissionStore(db, f.clock, logger.Get(), joinOpen{})
	return f
}

func (f *transmissionFixture) copyFrom(station int, opID int64, number uint32, data string) *models.UplinkCopy {
	return &models.UplinkCopy{
		Key:              models.TransmissionKey{TenantID: transmissionTenant, EndpointID: f.endpointID, SetupNumber: 1, PacketCnt: number},
		StationSessionID: f.sessions[station],
		Check:            models.CheckUnsigned,
		Message: &mioty.ULDataMessage{
			CommandType: mioty.CmdULData, OpId: opID, EpEui: transmissionEpEui, BsEui: f.stations[station], TenantID: transmissionTenant,
			RxTime: f.clock.Now().UnixNano(), PacketCnt: number, SNR: 10, RSSI: -80, UserData: []byte(data),
		},
	}
}

func (f *transmissionFixture) count(t *testing.T, query string) int {
	var n int
	require.NoError(t, f.db.Get(&n, query))
	return n
}

// Moments around the 500 ms in which copies of one transmission are collected.
const (
	earlyCopyAfter     = 100 * time.Millisecond
	lateCopyAfter      = 300 * time.Millisecond
	justBeforeDeadline = 199 * time.Millisecond
	acrossDeadline     = 2 * time.Millisecond
	lockWaitLimit      = 10 * time.Second
	lockWaitCheckEvery = 20 * time.Millisecond
)

func TestTwoCopiesBecomeOneReadingAtTheDeadline(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	first, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "aa"), nil)
	require.NoError(t, err)
	firstArrival := f.clock.Now()
	f.clock.Advance(lateCopyAfter)
	joined, err := f.store.Arrive(ctx, f.copyFrom(1, 1, 12, "aa"), nil)
	require.NoError(t, err)
	assert.Equal(t, models.ArrivalJoined, joined.Kind)
	assert.Equal(t, first.ReadingID, joined.ReadingID)

	f.clock.Advance(justBeforeDeadline)
	none, err := f.store.SettleNext(ctx, firstCandidate{}, nil)
	require.NoError(t, err)
	assert.Nil(t, none, "nothing is decided before the deadline")

	f.clock.Advance(acrossDeadline)
	settled, err := f.store.SettleNext(ctx, firstCandidate{}, nil)
	require.NoError(t, err)
	require.NotNil(t, settled)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages`))
	var row struct {
		ID         string    `db:"id"`
		ReceivedAt time.Time `db:"received_at"`
		Stations   string    `db:"base_stations"`
	}
	require.NoError(t, f.db.Get(&row, `SELECT id, received_at, base_stations::text AS base_stations FROM messages`))
	assert.Equal(t, first.ReadingID.String(), row.ID, "the reading id is the id announced at arrival")
	assert.WithinDuration(t, firstArrival, row.ReceivedAt, time.Millisecond, "the time of the reading is the first arrival")
	assert.Contains(t, row.Stations, "bsEui")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM message_delivery_outbox WHERE is_reading_identity`), "delivery rows carry the new form")
}

func TestDifferentContentIsOneTransmissionAndBothAreKept(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	_, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "aa"), nil)
	require.NoError(t, err)
	_, err = f.store.Arrive(ctx, f.copyFrom(1, 1, 12, "bb"), nil)
	require.NoError(t, err)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions`))
	assert.Equal(t, 2, f.count(t, `SELECT count(*) FROM uplink_candidates`))
}

func TestStationRetryGetsTheStoredAnswerAndStoresNothing(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	first, err := f.store.Arrive(ctx, f.copyFrom(0, 7, 12, "aa"), nil)
	require.NoError(t, err)
	again, err := f.store.Arrive(ctx, f.copyFrom(0, 7, 12, "aa"), nil)
	require.NoError(t, err)
	assert.Equal(t, models.ArrivalRetry, again.Kind)
	assert.Equal(t, first.ReadingID, again.ReadingID)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_candidates`))
	require.NoError(t, f.store.DeleteAnswer(ctx, f.sessions[0], 7))
	_, err = f.store.AnswerFor(ctx, f.sessions[0], 7)
	assert.Error(t, err)
}

func TestTwoWorkersNeverDecideTheSameTransmission(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	_, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "aa"), nil)
	require.NoError(t, err)
	f.clock.Advance(time.Second)
	results := make(chan *models.SettledTransmission, 2)
	for i := 0; i < 2; i++ {
		go func() {
			settled, settleErr := f.store.SettleNext(ctx, firstCandidate{}, nil)
			assert.NoError(t, settleErr)
			results <- settled
		}()
	}
	decided := 0
	for i := 0; i < 2; i++ {
		if <-results != nil {
			decided++
		}
	}
	assert.Equal(t, 1, decided)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages`))
}

func TestUsedNumberIsRecordedInItsBlock(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	_, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 1030, "aa"), nil)
	require.NoError(t, err)
	f.clock.Advance(time.Second)
	_, err = f.store.SettleNext(ctx, firstCandidate{}, nil)
	require.NoError(t, err)
	var block int64
	var bitmap []byte
	require.NoError(t, f.db.QueryRow(`SELECT block_index, bitmap FROM used_packet_counters`).Scan(&block, &bitmap))
	assert.EqualValues(t, 1, block)
	assert.NotZero(t, bitmap[(1030%models.CounterBlockBits)/bitsPerByte]&(1<<(1030%bitsPerByte)))
	assert.EqualValues(t, 1030, f.count(t, `SELECT highest_counter FROM packet_counter_states WHERE counter_kind = 'network'`))
}

func TestFailedDecisionLeavesNothingStored(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	_, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "aa"), nil)
	require.NoError(t, err)
	f.clock.Advance(time.Second)
	_, err = f.db.Exec(`ALTER TABLE message_delivery_outbox ADD CONSTRAINT refuse_all CHECK (false) NOT VALID`)
	require.NoError(t, err)
	_, err = f.store.SettleNext(ctx, firstCandidate{}, []models.DeliveryChannel{models.DeliveryChannelMQTT})
	require.Error(t, err)
	_, err = f.db.Exec(`ALTER TABLE message_delivery_outbox DROP CONSTRAINT refuse_all`)
	require.NoError(t, err)
	assert.Equal(t, 0, f.count(t, `SELECT count(*) FROM messages`)+f.count(t, `SELECT count(*) FROM used_packet_counters`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE status = 'open'`), "the transmission waits for the next try")
}

func TestCopiesAtAnyOffsetInsideTheWindowJoinOneTransmission(t *testing.T) {
	for _, offset := range []time.Duration{0, earlyCopyAfter, lateCopyAfter} {
		t.Run(offset.String(), func(t *testing.T) {
			f := newTransmissionFixture(t)
			ctx := testutil.TestContext()
			first, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "aa"), nil)
			require.NoError(t, err)
			f.clock.Advance(offset)

			joined, err := f.store.Arrive(ctx, f.copyFrom(1, 1, 12, "aa"), nil)

			require.NoError(t, err)
			assert.Equal(t, models.ArrivalJoined, joined.Kind)
			assert.Equal(t, first.ReadingID, joined.ReadingID)
			assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions`))
		})
	}
}

func TestARestartedWorkerDecidesWhatWasLeftOpen(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	_, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "aa"), nil)
	require.NoError(t, err)
	f.clock.Advance(mioty.TransmissionCollectionInterval + time.Millisecond)

	restarted := NewUplinkTransmissionStore(f.db, f.clock, logger.Get(), joinOpen{})
	settled, err := restarted.SettleNext(ctx, firstCandidate{}, nil)

	require.NoError(t, err)
	require.NotNil(t, settled)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages`))
	again, err := restarted.SettleNext(ctx, firstCandidate{}, nil)
	require.NoError(t, err)
	assert.Nil(t, again, "a decided transmission is never decided twice")
}

func TestANewSessionWithTheSameOperationNumberIsNoRetry(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	_, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "aa"), nil)
	require.NoError(t, err)

	other, err := f.store.Arrive(ctx, f.copyFrom(1, 1, 12, "aa"), nil)

	require.NoError(t, err)
	assert.NotEqual(t, models.ArrivalRetry, other.Kind)
}

func TestDecidedTransmissionsAreCleanedAfterThirtyDaysAndOpenOnesNever(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	_, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "aa"), nil)
	require.NoError(t, err)
	f.clock.Advance(mioty.TransmissionCollectionInterval + time.Millisecond)
	_, err = f.store.SettleNext(ctx, firstCandidate{}, nil)
	require.NoError(t, err)
	_, err = f.store.Arrive(ctx, f.copyFrom(0, 2, 13, "bb"), nil)
	require.NoError(t, err)

	removed, err := f.store.DeleteDecided(ctx)
	require.NoError(t, err)
	assert.Zero(t, removed, "a fresh decision stays")

	f.clock.Advance(models.DecidedTransmissionRetention + time.Millisecond)
	removed, err = f.store.DeleteDecided(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 1, removed)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE status = 'open'`), "an open transmission is never removed")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages`), "the reading itself stays")
}

type signedCandidate struct{}

func (signedCandidate) Decide(in *models.SettlementInput) (*models.SettlementPlan, error) {
	plan, err := firstCandidate{}.Decide(in)
	plan.SignatureChecked, plan.ValidSignature = true, true
	return plan, err
}

func TestAReadingWithAValidSignatureProvesTheSessionOnce(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	_, err := f.db.Exec(`UPDATE endpoints SET session_number = 0 WHERE id = $1`, f.endpointID)
	require.NoError(t, err)
	_, err = f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "aa"), nil)
	require.NoError(t, err)
	f.clock.Advance(mioty.TransmissionCollectionInterval + time.Millisecond)

	_, err = f.store.SettleNext(ctx, signedCandidate{}, nil)

	require.NoError(t, err)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM endpoints WHERE session_first_reading_at IS NOT NULL`))
}

type decides func(in *models.SettlementInput) *models.SettlementPlan

func (d decides) Decide(in *models.SettlementInput) (*models.SettlementPlan, error) {
	return d(in), nil
}

func rejectsEverything(in *models.SettlementInput) *models.SettlementPlan {
	return &models.SettlementPlan{Status: models.TransmissionSettled, Withheld: map[int64]string{in.Candidates[0].ID: mioty.WithheldInvalidSignature}}
}

func (f *transmissionFixture) realStore() *UplinkTransmissionStore {
	return NewUplinkTransmissionStore(f.db, f.clock, logger.Get(), models.ArrivalOrder{})
}

func (f *transmissionFixture) settleAfterDeadline(t *testing.T, store *UplinkTransmissionStore, settlement models.Settlement) {
	t.Helper()
	f.clock.Advance(mioty.TransmissionCollectionInterval + time.Millisecond)
	_, err := store.SettleNext(testutil.TestContext(), settlement, nil)
	require.NoError(t, err)
}

func TestARejectedCopyDoesNotCloseTheNumberForTheRealOne(t *testing.T) {
	f := newTransmissionFixture(t)
	store := f.realStore()
	ctx := testutil.TestContext()
	_, err := store.Arrive(ctx, f.copyFrom(0, 1, 12, "false"), nil)
	require.NoError(t, err)
	f.settleAfterDeadline(t, store, decides(rejectsEverything))
	f.clock.Advance(lateCopyAfter)

	genuine, err := store.Arrive(ctx, f.copyFrom(1, 1, 12, "real"), nil)

	require.NoError(t, err)
	assert.Equal(t, models.ArrivalNew, genuine.Kind, "the real copy gets a transmission of its own")
	f.settleAfterDeadline(t, store, firstCandidate{})
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages`))
	other, err := store.Arrive(ctx, f.copyFrom(0, 3, 12, "another"), nil)
	require.NoError(t, err)
	assert.Equal(t, models.ArrivalDiagnostic, other.Kind, "an accepted reading closes the number")
}

func TestACopyThatArrivesWhileTheDecisionRunsSeesTheDecision(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	first, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "aa"), nil)
	require.NoError(t, err)
	deciding, err := f.db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	_, err = deciding.Exec(`SELECT id FROM uplink_transmissions WHERE id = $1 FOR UPDATE`, first.TransmissionID)
	require.NoError(t, err)

	arrived := make(chan *models.ArrivalResult, 1)
	go func() {
		result, _ := f.store.Arrive(ctx, f.copyFrom(1, 1, 12, "aa"), nil)
		arrived <- result
	}()
	require.Eventually(t, func() bool {
		return f.count(t, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) > 0
	}, lockWaitLimit, lockWaitCheckEvery, "the arrival waits for the decision")
	_, err = deciding.Exec(`UPDATE uplink_transmissions SET status = 'settled', settled_at = now(), is_accepted = TRUE WHERE id = $1`, first.TransmissionID)
	require.NoError(t, err)
	require.NoError(t, deciding.Commit())

	result := <-arrived
	require.NotNil(t, result)
	assert.NotEqual(t, models.ArrivalJoined, result.Kind, "a settled transmission is never joined")
}

func TestTheDecisionSkipsATransmissionWhoseCopyIsBeingStored(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	first, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "aa"), nil)
	require.NoError(t, err)
	arriving, err := f.db.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = arriving.Rollback() }()
	_, err = arriving.Exec(`SELECT id FROM uplink_transmissions WHERE id = $1 FOR NO KEY UPDATE`, first.TransmissionID)
	require.NoError(t, err)
	f.clock.Advance(mioty.TransmissionCollectionInterval + time.Millisecond)

	settled, err := f.store.SettleNext(ctx, firstCandidate{}, nil)

	require.NoError(t, err)
	assert.Nil(t, settled)
}

var errPoisoned = errors.New("cannot be decided")

const otherTransmissionEpEui = transmissionEpEui + 1

func TestOneTransmissionThatCannotBeDecidedDoesNotStopOtherEndpoints(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	seedUplinkEndpoint(t, f.db, transmissionTenant, otherTransmissionEpEui)
	_, err := f.store.Arrive(ctx, f.copyFrom(0, 1, 12, "bad"), nil)
	require.NoError(t, err)
	f.clock.Advance(time.Millisecond)
	other := f.copyFrom(0, 2, 13, "good")
	other.Message.EpEui = otherTransmissionEpEui
	require.NoError(t, f.db.Get(&other.Key.EndpointID, `SELECT id FROM endpoints WHERE ep_eui = $1`, mioty.EUI64Bytes(otherTransmissionEpEui)))
	_, err = f.store.Arrive(ctx, other, nil)
	require.NoError(t, err)
	f.clock.Advance(mioty.TransmissionCollectionInterval + time.Millisecond)

	_, err = f.store.SettleNext(ctx, failsFor(12), nil)
	require.ErrorIs(t, err, errPoisoned)
	settled, err := f.store.SettleNext(ctx, failsFor(12), nil)

	require.NoError(t, err)
	require.NotNil(t, settled)
	assert.EqualValues(t, 13, settled.Transmission.PacketCnt)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE packet_cnt = 12 AND status = 'open' AND attempt_count = 1 AND retry_at > decide_at`),
		"the poisoned one waits, stays open and keeps its decision time")
}

// arriveTwo stores readings 12 and 13 of the endpoint, both due.
func (f *transmissionFixture) arriveTwo(t *testing.T) {
	t.Helper()
	for i, number := range []uint32{12, 13} {
		_, err := f.store.Arrive(testutil.TestContext(), f.copyFrom(0, int64(i+1), number, "reading"), nil)
		require.NoError(t, err)
		f.clock.Advance(time.Millisecond)
	}
	f.clock.Advance(mioty.TransmissionCollectionInterval)
}

// The application counter of an endpoint only goes up, so a later reading decided first would shut the earlier one out.
func TestALaterReadingWaitsForAnEarlierOneOfItsEndpoint(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	f.arriveTwo(t)

	_, err := f.store.SettleNext(ctx, failsFor(12), nil)
	require.ErrorIs(t, err, errPoisoned)
	waiting, err := f.store.SettleNext(ctx, firstCandidate{}, nil)
	require.NoError(t, err)
	assert.Nil(t, waiting)

	f.clock.Advance(mioty.TransmissionRetryBase + time.Second)
	for _, number := range []int64{12, 13} {
		settled, err := f.store.SettleNext(ctx, firstCandidate{}, nil)
		require.NoError(t, err)
		require.NotNil(t, settled)
		assert.Equal(t, number, settled.Transmission.PacketCnt)
	}
}

func TestAReadingWhoseDecisionKeepsFailingLetsTheLaterOnesGoOn(t *testing.T) {
	f := newTransmissionFixture(t)
	ctx := testutil.TestContext()
	f.arriveTwo(t)
	for range mioty.TransmissionOrderAttempts {
		_, err := f.store.SettleNext(ctx, failsFor(12), nil)
		require.ErrorIs(t, err, errPoisoned)
		waiting, err := f.store.SettleNext(ctx, failsFor(12), nil)
		if waiting != nil {
			assert.EqualValues(t, 13, waiting.Transmission.PacketCnt)
			assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE status = 'open' AND attempt_count = 3`))
			return
		}
		require.NoError(t, err)
		f.clock.Advance(mioty.TransmissionRetryCeiling)
	}
	t.Fatal("the later reading never went on")
}

func failsFor(number int64) models.Settlement {
	return settlementFunc(func(in *models.SettlementInput) (*models.SettlementPlan, error) {
		if in.Transmission.PacketCnt == number {
			return nil, errPoisoned
		}
		return firstCandidate{}.Decide(in)
	})
}

type settlementFunc func(in *models.SettlementInput) (*models.SettlementPlan, error)

func (f settlementFunc) Decide(in *models.SettlementInput) (*models.SettlementPlan, error) {
	return f(in)
}

func TestAWithheldReadingCarriesNoBytes(t *testing.T) {
	f := newTransmissionFixture(t)
	_, err := f.store.Arrive(testutil.TestContext(), f.copyFrom(0, 1, 12, "secret"), nil)
	require.NoError(t, err)

	f.settleAfterDeadline(t, f.store, decides(func(in *models.SettlementInput) *models.SettlementPlan {
		return &models.SettlementPlan{Status: models.TransmissionSettled, WinnerID: in.Candidates[0].ID, WithholdsData: true, Reason: mioty.WithheldUnprotected}
	}))

	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM messages WHERE octet_length(user_data) = 0`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_candidates WHERE octet_length(user_data) > 0`), "the bytes stay on the copy")
}

func TestOnlyAnAcceptedReadingOfTheCurrentSessionMovesTheDevice(t *testing.T) {
	read := func(f *transmissionFixture) int64 {
		var n int64
		require.NoError(t, f.db.Get(&n, `SELECT packet_cnt FROM endpoints WHERE id = $1`, f.endpointID))
		return n
	}
	t.Run("a reading that used no number", func(t *testing.T) {
		f := newTransmissionFixture(t)
		_, err := f.store.Arrive(testutil.TestContext(), f.copyFrom(0, 1, 900, "aa"), nil)
		require.NoError(t, err)
		f.settleAfterDeadline(t, f.store, decides(func(in *models.SettlementInput) *models.SettlementPlan {
			return &models.SettlementPlan{Status: models.TransmissionSettled, WinnerID: in.Candidates[0].ID, WithholdsData: true}
		}))
		assert.Zero(t, read(f))
	})
	t.Run("a reading of an old session", func(t *testing.T) {
		f := newTransmissionFixture(t)
		_, err := f.store.Arrive(testutil.TestContext(), f.copyFrom(0, 1, 900, "aa"), nil)
		require.NoError(t, err)
		_, err = f.db.Exec(`UPDATE endpoints SET session_number = session_number + 1 WHERE id = $1`, f.endpointID)
		require.NoError(t, err)
		f.settleAfterDeadline(t, f.store, firstCandidate{})
		assert.Zero(t, read(f))
	})
	t.Run("an accepted reading of the current session", func(t *testing.T) {
		f := newTransmissionFixture(t)
		_, err := f.store.Arrive(testutil.TestContext(), f.copyFrom(0, 1, 900, "aa"), nil)
		require.NoError(t, err)
		f.settleAfterDeadline(t, f.store, firstCandidate{})
		assert.EqualValues(t, 900, read(f))
	})
}
