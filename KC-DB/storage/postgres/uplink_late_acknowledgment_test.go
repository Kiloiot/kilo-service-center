package postgres

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

func acknowledgingPlan(in *models.SettlementInput) *models.SettlementPlan {
	plan, _ := firstCandidate{}.Decide(in)
	plan.Acknowledges = true
	return plan
}

func (f *transmissionFixture) seedTransmittedCommand(t *testing.T, queID, window int64) {
	t.Helper()
	_, err := f.db.Exec(`
		INSERT INTO downlink_queue (que_id, ep_eui, tenant_id, organization_id, payload, status, priority, transmission_packet_cnt, transmitted_at, earliest_at, latest_at)
		VALUES ($1, $2, $3, $4, '\x01', 'transmitted', 0, $5, NOW(), NULL, NULL)`,
		queID, mioty.EUI64Bytes(transmissionEpEui), transmissionTenant, uuid.New(), window)
	require.NoError(t, err)
}

func (f *transmissionFixture) decideAcknowledging(t *testing.T, number uint32) {
	t.Helper()
	_, err := f.store.Arrive(testutil.TestContext(), f.copyFrom(0, 1, number, "aa"), nil)
	require.NoError(t, err)
	f.clock.Advance(500e6)
	_, err = f.store.SettleNext(testutil.TestContext(), decides(acknowledgingPlan), []models.DeliveryChannel{models.DeliveryChannelMQTTDownlinkAck})
	require.NoError(t, err)
}

func TestAnAcknowledgmentWithoutAResultYetWaitsWithTheReading(t *testing.T) {
	f := newTransmissionFixture(t)

	f.decideAcknowledging(t, 12)

	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE ack_channels = '{mqtt_downlink_ack}'`))
	assert.Zero(t, f.count(t, `SELECT count(*) FROM message_delivery_outbox WHERE acknowledged_downlink_id IS NOT NULL`))
}

func TestAnAcknowledgmentWithItsResultAlreadyThereWaitsForNothing(t *testing.T) {
	f := newTransmissionFixture(t)
	f.seedTransmittedCommand(t, 700, 11)

	f.decideAcknowledging(t, 12)

	assert.Zero(t, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE ack_channels IS NOT NULL`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM message_delivery_outbox WHERE acknowledged_downlink_id IS NOT NULL`))
}

func TestTheResultThatArrivesLateCompletesTheAcknowledgmentOnce(t *testing.T) {
	f := newTransmissionFixture(t)
	f.decideAcknowledging(t, 12)
	f.seedTransmittedCommand(t, 701, 11)

	first, err := f.store.AcknowledgePending(testutil.TestContext(), transmissionTenant, transmissionEpEui, 11)
	require.NoError(t, err)
	second, err := f.store.AcknowledgePending(testutil.TestContext(), transmissionTenant, transmissionEpEui, 11)
	require.NoError(t, err)

	require.NotNil(t, first)
	assert.EqualValues(t, 701, first.QueID)
	assert.Nil(t, second, "a repeated result acknowledges nothing again")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM message_delivery_outbox WHERE acknowledged_downlink_id IS NOT NULL`))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM downlink_queue WHERE endpoint_acked_at IS NOT NULL`))
	assert.Zero(t, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE ack_channels IS NOT NULL`))
}

func TestTwoWorkersMatchingTheSameResultAcknowledgeOnce(t *testing.T) {
	f := newTransmissionFixture(t)
	f.decideAcknowledging(t, 12)
	f.seedTransmittedCommand(t, 702, 11)
	results := make(chan *models.DownlinkAcknowledged, 2)

	for range 2 {
		go func() {
			acknowledged, err := f.store.AcknowledgePending(testutil.TestContext(), transmissionTenant, transmissionEpEui, 11)
			if err != nil {
				acknowledged = nil
			}
			results <- acknowledged
		}()
	}
	matched := 0
	for range 2 {
		if <-results != nil {
			matched++
		}
	}

	assert.Equal(t, 1, matched)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM message_delivery_outbox WHERE acknowledged_downlink_id IS NOT NULL`))
}

func TestAResultOfAnotherWindowOrAnotherSessionDoesNotCompleteIt(t *testing.T) {
	f := newTransmissionFixture(t)
	f.decideAcknowledging(t, 12)
	f.seedTransmittedCommand(t, 703, 9)

	other, err := f.store.AcknowledgePending(testutil.TestContext(), transmissionTenant, transmissionEpEui, 9)
	require.NoError(t, err)
	assert.Nil(t, other, "the reading acknowledges the window before its own number")

	f.seedTransmittedCommand(t, 704, 11)
	_, err = f.db.Exec(`UPDATE endpoints SET session_number = session_number + 1 WHERE id = $1`, f.endpointID)
	require.NoError(t, err)
	moved, err := f.store.AcknowledgePending(testutil.TestContext(), transmissionTenant, transmissionEpEui, 11)
	require.NoError(t, err)
	assert.Nil(t, moved, "a reading of an earlier session acknowledges nothing")
}

func TestAResultForAnotherTenantDoesNotCompleteIt(t *testing.T) {
	f := newTransmissionFixture(t)
	f.decideAcknowledging(t, 12)
	f.seedTransmittedCommand(t, 705, 11)

	other, err := f.store.AcknowledgePending(testutil.TestContext(), transmissionTenant+1, transmissionEpEui, 11)

	require.NoError(t, err)
	assert.Nil(t, other)
}

func TestAResultStoredWhileTheDecisionIsStillOpenFindsTheAcknowledgmentItKeeps(t *testing.T) {
	f := newTransmissionFixture(t)
	_, err := f.store.Arrive(testutil.TestContext(), f.copyFrom(0, 1, 12, "aa"), nil)
	require.NoError(t, err)
	f.clock.Advance(500e6)
	_, err = f.store.SettleNext(testutil.TestContext(), firstCandidate{}, nil)
	require.NoError(t, err)
	f.seedTransmittedCommand(t, 703, 11)

	decision, err := f.db.Beginx()
	require.NoError(t, err)
	defer func() { _ = decision.Rollback() }()
	_, err = decision.Exec(`SELECT 1 FROM endpoints WHERE id = $1 FOR UPDATE`, f.endpointID)
	require.NoError(t, err)
	_, err = decision.Exec(`UPDATE uplink_transmissions SET ack_channels = '{mqtt_downlink_ack}' WHERE endpoint_id = $1`, f.endpointID)
	require.NoError(t, err)

	matched := make(chan *models.DownlinkAcknowledged, 1)
	go func() {
		acknowledged, matchErr := f.store.AcknowledgePending(testutil.TestContext(), transmissionTenant, transmissionEpEui, 11)
		assert.NoError(t, matchErr)
		matched <- acknowledged
	}()
	for waiting := 0; waiting == 0; {
		select {
		case early := <-matched:
			require.Fail(t, "the match ran before the decision ended", "%v", early)
			return
		default:
			require.NoError(t, f.db.Get(&waiting, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()`))
		}
	}
	require.NoError(t, decision.Commit())

	acknowledged := <-matched
	require.NotNil(t, acknowledged)
	assert.EqualValues(t, 703, acknowledged.QueID)
	assert.Zero(t, f.count(t, `SELECT count(*) FROM uplink_transmissions WHERE ack_channels IS NOT NULL`))
}
