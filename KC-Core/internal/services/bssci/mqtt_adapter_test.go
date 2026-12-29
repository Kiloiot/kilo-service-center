package bssciservices

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-MQTT/pkg/mqtt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

// errTestBrokerDown is the fixture publish error for the MQTT adapter tests.
var errTestBrokerDown = errors.New("broker down")

// mockDeviceEventPublisher records PublishDeviceEvent calls.
type mockDeviceEventPublisher struct {
	mu        sync.Mutex
	calls     []deviceEventCall
	returnErr error
}

type deviceEventCall struct {
	OrgUUID   string
	EpEUIHex  string
	EventType string
	Payload   []byte
}

func (m *mockDeviceEventPublisher) PublishDeviceEvent(_ context.Context, orgUUID string, epEUIHex string, eventType string, payload []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, deviceEventCall{
		OrgUUID:   orgUUID,
		EpEUIHex:  epEUIHex,
		EventType: eventType,
		Payload:   payload,
	})
	return m.returnErr
}

func (m *mockDeviceEventPublisher) lastCall() deviceEventCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls[len(m.calls)-1]
}

func (m *mockDeviceEventPublisher) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

// Compile-time interface assertion
var _ mqtt.DeviceEventPublisher = (*mockDeviceEventPublisher)(nil)

func TestMQTTAdapter_PublishUplink_CorrectPayloadAndTopic(t *testing.T) {
	t.Parallel()
	mock := &mockDeviceEventPublisher{}
	adapter := NewMQTTAdapter(mock)

	err := adapter.PublishUplink(testutil.TestContext(), "org-uuid-123", &mioty.ULDataMessage{
		EpEui: 0x70B3D59CD00009E6, BsEui: 0xABCDEF1234567890,
		RSSI: -80.5, SNR: 15.2, RxTime: 1700000000000000000, PacketCnt: 42, UserData: []byte("hello"),
	})

	require.NoError(t, err)
	require.Equal(t, 1, mock.callCount())

	call := mock.lastCall()
	assert.Equal(t, "org-uuid-123", call.OrgUUID)
	assert.Equal(t, "70b3d59cd00009e6", call.EpEUIHex)
	assert.Equal(t, mqtt.DeviceEventUp, call.EventType)

	// Verify JSON payload
	var payload map[string]interface{}
	err = json.Unmarshal(call.Payload, &payload)
	require.NoError(t, err)
	assert.Equal(t, "abcdef1234567890", payload["bsEui"])
	assert.InDelta(t, -80.5, payload["rssi"], 0.01)
	assert.InDelta(t, 15.2, payload["snr"], 0.01)
	assert.Equal(t, float64(42), payload["cnt"])
}

func TestMQTTAdapter_PublishUplink_CarriesTheDownlinkWindowFlags(t *testing.T) {
	t.Parallel()
	mock := &mockDeviceEventPublisher{}
	adapter := NewMQTTAdapter(mock)

	err := adapter.PublishUplink(testutil.TestContext(), "org-uuid-123", &mioty.ULDataMessage{
		EpEui: 0x70B3D59CD00009E6, BsEui: 0xABCDEF1234567890, PacketCnt: 43,
		DlOpen: true, ResponseExp: true, DlAck: false,
	})
	require.NoError(t, err)

	var payload map[string]interface{}
	require.NoError(t, json.Unmarshal(mock.lastCall().Payload, &payload))
	assert.Equal(t, true, payload["dlOpen"], "a subscriber learns the endpoint opened a downlink window")
	assert.Equal(t, true, payload["responseExp"])
	assert.Equal(t, false, payload["dlAck"])
	assert.Equal(t, float64(43), payload["cnt"], "the published fields stay unchanged")
}

func TestMQTTAdapter_PublishUplink_CarriesEveryUplinkField(t *testing.T) {
	t.Parallel()
	mock := &mockDeviceEventPublisher{}
	adapter := NewMQTTAdapter(mock)
	eqSnr, rxDuration, format := 19.8, int64(250000000), uint8(3)
	profile, mode, dup := "DC927W", "ulp", true
	dlRxSnr, dlRxRssi := 12.5, -90.25
	subpackets := &mioty.Subpackets{SNR: []float64{20, 21}, RSSI: []float64{-45, -46}, Frequency: []int64{868180000, 868220000}}

	err := adapter.PublishUplink(testutil.TestContext(), "org", &mioty.ULDataMessage{
		EpEui: 0x70B3D56770111505, BsEui: 0x70B3D59CD00009E6, RSSI: -45.3, SNR: 29.2, RxTime: 1790769339000000000,
		PacketCnt: 96, UserData: []byte{0x00, 0x29}, EqSnr: &eqSnr, RxDuration: &rxDuration, Profile: &profile,
		Mode: &mode, Format: &format, Subpackets: subpackets, Duplicate: &dup, PacketCntReused: true,
		BaseStations: []mioty.BaseStationReception{
			{BsEui: 0x70B3D59CD00009E6, RxTime: 1790769339000000000, Snr: 29.2, Rssi: -45.3, EqSnr: &eqSnr, DlRxSnr: &dlRxSnr, DlRxRssi: &dlRxRssi, Profile: &profile, Mode: &mode, Subpackets: subpackets},
			{BsEui: 0x70B3D59CD00009BB, RxTime: 1790769339000000100, Snr: 3.5, Rssi: -120.5},
		},
		DecodedPayload:   json.RawMessage(`{"temperature":41}`),
		DecodeStatus:     "success",
		BlueprintTypeEUI: []byte{0x70, 0xB3, 0xD5, 0x67, 0x70, 0x11, 0x00, 0x00},
	})
	require.NoError(t, err)

	var payload map[string]interface{}
	require.NoError(t, json.Unmarshal(mock.lastCall().Payload, &payload))
	assert.Equal(t, "70b3d56770111505", payload["epEui"])
	assert.InDelta(t, 19.8, payload["eqSnr"], 0.001)
	assert.Equal(t, float64(250000000), payload["rxDuration"])
	assert.Equal(t, "DC927W", payload["profile"])
	assert.Equal(t, "ulp", payload["mode"])
	assert.Equal(t, float64(3), payload["format"])
	assert.Equal(t, true, payload["duplicate"])
	assert.Equal(t, true, payload["packetCntReused"])
	assert.Equal(t, "success", payload["decodeStatus"])
	assert.Equal(t, "70b3d56770110000", payload["blueprintTypeEui"])
	assert.Equal(t, map[string]interface{}{"temperature": float64(41)}, payload["decodedPayload"])
	assert.Equal(t, []interface{}{float64(868180000), float64(868220000)}, payload["subpackets"].(map[string]interface{})["frequency"])

	stations := payload["baseStations"].([]interface{})
	require.Len(t, stations, 2, "every receiving station is published")
	first := stations[0].(map[string]interface{})
	assert.Equal(t, "70b3d59cd00009e6", first["bsEui"])
	assert.Equal(t, "DC927W", first["profile"])
	assert.InDelta(t, 12.5, first["dlRxSnr"], 0.001)
	assert.InDelta(t, -90.25, first["dlRxRssi"], 0.001)
	assert.Equal(t, "70b3d59cd00009bb", stations[1].(map[string]interface{})["bsEui"])
}

func TestMQTTAdapter_PublishUplink_ReportsWhyAPayloadWasNotDecoded(t *testing.T) {
	t.Parallel()
	mock := &mockDeviceEventPublisher{}
	adapter := NewMQTTAdapter(mock)

	err := adapter.PublishUplink(testutil.TestContext(), "org", &mioty.ULDataMessage{
		EpEui: 1, BsEui: 2, DecodeStatus: "failed", DecodeErrorCode: "blueprint.decode.payload_too_short",
	})
	require.NoError(t, err)

	var payload map[string]interface{}
	require.NoError(t, json.Unmarshal(mock.lastCall().Payload, &payload))
	assert.Equal(t, "failed", payload["decodeStatus"])
	assert.Equal(t, "blueprint.decode.payload_too_short", payload["decodeErrorCode"])
	assert.NotContains(t, payload, "decodedPayload")
	assert.NotContains(t, payload, "blueprintTypeEui")
}

func TestMQTTAdapter_PublishUplink_ReadingIdentityComesAsAPairOrNotAtAll(t *testing.T) {
	t.Parallel()
	arrived := time.Date(2026, 12, 24, 10, 0, 0, 123456000, time.UTC)
	cases := map[string]struct {
		msg      mioty.ULDataMessage
		identity bool
	}{
		"a reading carries both":                                 {mioty.ULDataMessage{ID: "6f1c2d3e-0000-4000-8000-000000000001", ReceivedAt: arrived, IsReadingIdentity: true}, true},
		"a delivery queued before the update keeps its old form": {mioty.ULDataMessage{ID: "42", ReceivedAt: arrived}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			mock := &mockDeviceEventPublisher{}
			tc.msg.EpEui, tc.msg.BsEui = 1, 2

			require.NoError(t, NewMQTTAdapter(mock).PublishUplink(testutil.TestContext(), "org", &tc.msg))

			var payload map[string]interface{}
			require.NoError(t, json.Unmarshal(mock.lastCall().Payload, &payload))
			if !tc.identity {
				assert.NotContains(t, payload, "readingId")
				assert.NotContains(t, payload, "receivedAtUs")
				return
			}
			assert.Equal(t, tc.msg.ID, payload["readingId"])
			assert.EqualValues(t, arrived.UnixMicro(), payload["receivedAtUs"])
		})
	}
}

func TestMQTTAdapter_PublishUplink_ZeroPaddedEUI(t *testing.T) {
	t.Parallel()
	mock := &mockDeviceEventPublisher{}
	adapter := NewMQTTAdapter(mock)

	err := adapter.PublishUplink(testutil.TestContext(), "org", &mioty.ULDataMessage{EpEui: 0x00000001, BsEui: 0x00000002})

	require.NoError(t, err)
	call := mock.lastCall()
	assert.Equal(t, "0000000000000001", call.EpEUIHex)

	var payload map[string]interface{}
	err = json.Unmarshal(call.Payload, &payload)
	require.NoError(t, err)
	assert.Equal(t, "0000000000000002", payload["bsEui"])
}

func TestMQTTAdapter_PublishAttach_CorrectPayload(t *testing.T) {
	t.Parallel()
	mock := &mockDeviceEventPublisher{}
	adapter := NewMQTTAdapter(mock)

	heardBy := uint64(0xABCDEF1234567890)
	err := adapter.PublishAttach(testutil.TestContext(), "org-uuid",
		0x70B3D59CD00009E6, &heardBy)

	require.NoError(t, err)
	call := mock.lastCall()
	assert.Equal(t, "org-uuid", call.OrgUUID)
	assert.Equal(t, "70b3d59cd00009e6", call.EpEUIHex)
	assert.Equal(t, mqtt.DeviceEventAttach, call.EventType)

	var payload map[string]interface{}
	err = json.Unmarshal(call.Payload, &payload)
	require.NoError(t, err)
	assert.Equal(t, "70b3d59cd00009e6", payload["epEui"])
	assert.Equal(t, "abcdef1234567890", payload["bsEui"])
	assert.Equal(t, "attach", payload["event"])
}

// An attach or detach decided in the service center was heard by no base
// station, so its event names none.
func TestMQTTAdapter_ServiceCenterDecisionNamesNoStation(t *testing.T) {
	t.Parallel()
	mock := &mockDeviceEventPublisher{}
	adapter := NewMQTTAdapter(mock)

	for _, publish := range []func(context.Context, string, uint64, *uint64) error{adapter.PublishAttach, adapter.PublishDetach} {
		require.NoError(t, publish(testutil.TestContext(), "org-uuid", 0x70B3D59CD00009E6, nil))
		var payload map[string]interface{}
		require.NoError(t, json.Unmarshal(mock.lastCall().Payload, &payload))
		assert.Equal(t, "70b3d59cd00009e6", payload["epEui"])
		assert.NotContains(t, payload, "bsEui")
	}
}

func TestMQTTAdapter_PublishDetach_CorrectPayload(t *testing.T) {
	t.Parallel()
	mock := &mockDeviceEventPublisher{}
	adapter := NewMQTTAdapter(mock)

	heardBy := uint64(0xABCDEF1234567890)
	err := adapter.PublishDetach(testutil.TestContext(), "org-uuid",
		0x70B3D59CD00009E6, &heardBy)

	require.NoError(t, err)
	call := mock.lastCall()
	assert.Equal(t, mqtt.DeviceEventDetach, call.EventType)

	var payload map[string]interface{}
	err = json.Unmarshal(call.Payload, &payload)
	require.NoError(t, err)
	assert.Equal(t, "70b3d59cd00009e6", payload["epEui"])
	assert.Equal(t, "abcdef1234567890", payload["bsEui"])
	assert.Equal(t, "detach", payload["event"])
}

func TestMQTTAdapter_PublishDownlinkResult_CorrectPayload(t *testing.T) {
	t.Parallel()
	mock := &mockDeviceEventPublisher{}
	adapter := NewMQTTAdapter(mock)

	err := adapter.PublishDownlinkResult(testutil.TestContext(), "org-uuid", "", &mioty.DLDataResult{
		EpEui: 0x70B3D59CD00009E6, QueId: 12345, Result: "success",
	})

	require.NoError(t, err)
	call := mock.lastCall()
	assert.Equal(t, mqtt.DeviceEventDownlinkResult, call.EventType)

	var payload map[string]interface{}
	err = json.Unmarshal(call.Payload, &payload)
	require.NoError(t, err)
	assert.Equal(t, "70b3d59cd00009e6", payload["epEui"])
	assert.Equal(t, float64(12345), payload["queId"])
	assert.Equal(t, "success", payload["result"])
}

func TestMQTTAdapter_PublishDownlinkResult_SentCarriesTheTransmission(t *testing.T) {
	t.Parallel()
	mock := &mockDeviceEventPublisher{}
	adapter := NewMQTTAdapter(mock)
	txTime := int64(1790507999020943879)
	packetCnt := uint32(44)
	bsEui := uint64(0x70B3D59CD00009E6)

	err := adapter.PublishDownlinkResult(testutil.TestContext(), "org-uuid", "", &mioty.DLDataResult{
		EpEui: 0x70B3D5677011150A, QueId: 9007199254740991, Result: mioty.ResultSent,
		TxTime: &txTime, PacketCnt: &packetCnt, BsEui: &bsEui,
	})
	require.NoError(t, err)

	var payload map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(mock.lastCall().Payload, &payload))
	assert.JSONEq(t, `"70b3d59cd00009e6"`, string(payload["bsEui"]))
	assert.Equal(t, "1790507999020943879", string(payload["txTime"]))
	assert.Equal(t, "44", string(payload["packetCnt"]))
	assert.Equal(t, "9007199254740991", string(payload["queId"]))
}

func TestMQTTAdapter_PublishDownlinkResult_NotSentOmitsTheTransmission(t *testing.T) {
	t.Parallel()
	mock := &mockDeviceEventPublisher{}
	adapter := NewMQTTAdapter(mock)

	err := adapter.PublishDownlinkResult(testutil.TestContext(), "org-uuid", "", &mioty.DLDataResult{
		EpEui: 0x70B3D5677011150A, QueId: 7, Result: mioty.DLDataResultExpired,
	})
	require.NoError(t, err)

	var payload map[string]interface{}
	require.NoError(t, json.Unmarshal(mock.lastCall().Payload, &payload))
	assert.Equal(t, mioty.DLDataResultExpired, payload["result"])
	for _, key := range []string{"bsEui", "txTime", "packetCnt"} {
		assert.NotContains(t, payload, key, "only a sent result reports its transmission")
	}
}

// TestMQTTAdapter_PublishDownlinkResult_CarriesTheCommandRef: every result
// carries the ref of the MQTT command that queued the downlink; a downlink
// queued without one reports none.
func TestMQTTAdapter_PublishDownlinkResult_CarriesTheCommandRef(t *testing.T) {
	t.Parallel()
	for _, result := range []string{mioty.ResultSent, mioty.ResultExpired, mioty.ResultInvalid} {
		for _, ref := range []string{"order-17", ""} {
			mock := &mockDeviceEventPublisher{}
			require.NoError(t, NewMQTTAdapter(mock).PublishDownlinkResult(testutil.TestContext(), "org-uuid", ref,
				&mioty.DLDataResult{EpEui: 0x70B3D59CD00009E6, QueId: 12345, Result: result}))

			var payload map[string]interface{}
			require.NoError(t, json.Unmarshal(mock.lastCall().Payload, &payload))
			if ref == "" {
				assert.NotContains(t, payload, "ref", "%s without a ref", result)
				continue
			}
			assert.Equal(t, ref, payload["ref"], result)
		}
	}
}

// TestMQTTAdapter_PublishDownlinkAcknowledged_Payload pins the acknowledged
// result: the downlink's queue id, the window the endpoint acknowledged and
// the command's ref, on the downlink_result topic of the endpoint.
func TestMQTTAdapter_PublishDownlinkAcknowledged_Payload(t *testing.T) {
	t.Parallel()
	mock := &mockDeviceEventPublisher{}
	adapter := NewMQTTAdapter(mock)

	require.NoError(t, adapter.PublishDownlinkAcknowledged(testutil.TestContext(), "org-uuid", "order-17",
		0x70B3D5677011150A, 9007199254740991, 44))

	call := mock.lastCall()
	assert.Equal(t, "org-uuid", call.OrgUUID)
	assert.Equal(t, "70b3d5677011150a", call.EpEUIHex)
	assert.Equal(t, mqtt.DeviceEventDownlinkResult, call.EventType)
	assert.JSONEq(t, `{"epEui":"70b3d5677011150a","queId":9007199254740991,"result":"acknowledged","packetCnt":44,"ref":"order-17"}`,
		string(call.Payload))

	require.NoError(t, adapter.PublishDownlinkAcknowledged(testutil.TestContext(), "org-uuid", "",
		0x70B3D5677011150A, 7, 0))
	assert.JSONEq(t, `{"epEui":"70b3d5677011150a","queId":7,"result":"acknowledged","packetCnt":0}`,
		string(mock.lastCall().Payload), "a downlink queued without a ref reports none")
}

// qosRecordingBroker records the QoS of every message published through it.
type qosRecordingBroker struct {
	mqtt.Publisher
	mu  sync.Mutex
	qos []byte
}

func (b *qosRecordingBroker) Publish(_ context.Context, _ string, qos byte, _ bool, _ interface{}) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.qos = append(b.qos, qos)
	return nil
}

// TestMQTTAdapter_DownlinkResultsPublishAtLeastOnce covers both downlink_result
// paths over the real topic publisher: the reporter's sent, expired and
// invalid results and the delivery outbox's acknowledged result.
func TestMQTTAdapter_DownlinkResultsPublishAtLeastOnce(t *testing.T) {
	t.Parallel()
	broker := &qosRecordingBroker{}
	adapter := NewMQTTAdapter(mqtt.NewPublisher(broker, "mioty"))
	ctx := testutil.TestContext()

	for _, result := range []string{mioty.ResultSent, mioty.ResultExpired, mioty.ResultInvalid} {
		require.NoError(t, adapter.PublishDownlinkResult(ctx, "org-uuid", "order-17",
			&mioty.DLDataResult{EpEui: 0x70B3D59CD00009E6, QueId: 12345, Result: result}))
	}
	require.NoError(t, adapter.PublishDownlinkAcknowledged(ctx, "org-uuid", "order-17", 0x70B3D59CD00009E6, 12345, 44))

	assert.Equal(t, []byte{mqtt.QoSAtLeastOnce, mqtt.QoSAtLeastOnce, mqtt.QoSAtLeastOnce, mqtt.QoSAtLeastOnce}, broker.qos)
}

func TestMQTTAdapter_PropagatesPublishError(t *testing.T) {
	t.Parallel()
	mock := &mockDeviceEventPublisher{returnErr: errTestBrokerDown}
	adapter := NewMQTTAdapter(mock)

	err := adapter.PublishUplink(testutil.TestContext(), "org", &mioty.ULDataMessage{EpEui: 1, BsEui: 2})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "broker down")
}
