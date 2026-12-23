package nettransport

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/vmihailenco/msgpack/v5"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/nettransport/testsupport"
	dbconfig "github.com/Kiloiot/kilo-service-center/KC-DB/common/config"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// Radio bursts of the longest uplink: 255 PHY bytes at code rate 1/3, one
// coded byte per burst, sent twice under repetition.
const largestUplinkRadioBursts = 2 * 3 * 255

// dlDataQueBatchAtLimit is the largest dlDataQue batch of full-length
// payloads MaxPayloadElements admits.
const dlDataQueBatchAtLimit = 320

func fullPayload(size int) []int {
	payload := make([]int, size)
	for i := range payload {
		payload[i] = 0xff
	}
	return payload
}

func subpacketArray() []float64 {
	return make([]float64, largestUplinkRadioBursts)
}

func largestLegitimateMessages() map[string]interface{} {
	counters := make([]uint32, dlDataQueBatchAtLimit)
	payloads := make([][]int, dlDataQueBatchAtLimit)
	acks := make([][]int, MaxPayloadHeavyValues-3)
	for i := range payloads {
		counters[i] = uint32(i)
		payloads[i] = fullPayload(mioty.MaxDLUserDataBytes)
	}
	for i := range acks {
		acks[i] = []int{}
	}
	return map[string]interface{}{
		"bssci ulData": map[string]interface{}{
			"command": "ulData", "opId": int64(1), "epEui": uint64(1), "rxTime": uint64(1), "rxDuration": nil,
			"packetCnt": uint32(1), "snr": 1.0, "rssi": -100.0, "eqSnr": nil, "profile": nil, "mode": nil,
			"userData": fullPayload(mioty.MaxULUserDataBytes), "format": nil,
			"subpackets": map[string]interface{}{
				"snr": subpacketArray(), "rssi": subpacketArray(), "frequency": subpacketArray(), "phase": subpacketArray(),
			},
			"dlOpen": true, "responseExp": true, "dlAck": false,
		},
		"bssci statusRsp": map[string]interface{}{
			"command": "statusRsp", "opId": int64(-1), "code": 0, "message": "ok", "time": uint64(1),
			"dutyCycle": 0.01, "geoLocation": []float64{52.5, 13.4, 34}, "uptime": 1, "temp": 40.0,
			"cpuLoad": 0.1, "memLoad": 0.2, "config": map[string]interface{}{"profile": "eu1", "channels": []int{1, 2, 3}},
		},
		"bssci vm.statusRsp": map[string]interface{}{
			"command": "vm.statusRsp", "opId": int64(-1), "macTypes": make([]int, 256),
		},
		"scaci dlDataQue batch of full payloads": map[string]interface{}{
			"command": "dlDataQue", "opId": int64(1), "epEui": uint64(1), "queId": uint64(1), "cntDepend": true,
			"packetCnt": counters, "userData": payloads, "format": 0, "prio": 1.0, "responseExp": true,
			"responsePrio": false, "dlWindReq": false, "expOnly": false,
		},
		"scaci dlDataQue batch of acknowledgements": map[string]interface{}{
			"command": "dlDataQue", "opId": int64(1), "epEui": uint64(1), "queId": uint64(1), "cntDepend": true,
			"packetCnt": make([]uint32, len(acks)), "userData": acks,
		},
		"scaci register": map[string]interface{}{
			"command": "register", "opId": int64(1), "epEui": uint64(1), "nwkKey": fullPayload(dbconfig.SessionKeySize),
			"shAddr": 1, "lastPacketCnt": 0, "bidi": true,
		},
		"scaci connect": map[string]interface{}{
			"command": "connect", "opId": int64(0), "version": "1.0.0", "snAcUuid": make([]int, 16), "snResume": false,
		},
	}
}

func TestPayloadLimitsAdmitTheLargestLegitimateMessages(t *testing.T) {
	for name, message := range largestLegitimateMessages() {
		t.Run(name, func(t *testing.T) {
			frame, err := msgpack.Marshal(message)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if len(frame) > dbconfig.MaxMessageSize {
				t.Fatalf("legitimate frame of %d bytes exceeds the frame limit", len(frame))
			}
			if err := ValidateMessagePack(frame); err != nil {
				t.Fatalf("legitimate message refused: %v", err)
			}
			var decoded map[string]interface{}
			if err := msgpack.Unmarshal(frame, &decoded); err != nil {
				t.Fatalf("decode: %v", err)
			}
			jsonFrame, err := json.Marshal(message)
			if err != nil {
				t.Fatalf("marshal json: %v", err)
			}
			if err := ValidateJSON(jsonFrame); err != nil {
				t.Fatalf("legitimate JSON message refused: %v", err)
			}
		})
	}
}

func TestPayloadLimitsRefuseAmplifyingStructures(t *testing.T) {
	for name, frame := range testsupport.AmplifyingMessagePackFrames() {
		t.Run("msgpack "+name, func(t *testing.T) {
			if err := ValidateMessagePack(frame); !errors.Is(err, ErrPayloadStructureTooLarge) {
				t.Fatalf("expected ErrPayloadStructureTooLarge, got %v", err)
			}
		})
	}
	for name, frame := range testsupport.AmplifyingJSONFrames() {
		t.Run("json "+name, func(t *testing.T) {
			if err := ValidateJSON(frame); !errors.Is(err, ErrPayloadStructureTooLarge) {
				t.Fatalf("expected ErrPayloadStructureTooLarge, got %v", err)
			}
		})
	}
}

func TestPayloadLimitsRefuseOneValuePastEachLimit(t *testing.T) {
	cases := map[string]interface{}{
		"elements past the limit":     map[string]interface{}{"a": make([]int, MaxPayloadElements)},
		"heavy values past the limit": map[string]interface{}{"a": make([]interface{}, MaxPayloadHeavyValues-1)},
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			if err := ValidateMessagePack(mustMarshal(t, value)); !errors.Is(err, ErrPayloadStructureTooLarge) {
				t.Fatalf("expected ErrPayloadStructureTooLarge, got %v", err)
			}
		})
	}
	nesting := map[string][]byte{
		"nesting past the limit": nestedFixarrays(MaxPayloadDepth + 1),
		"million-deep nesting":   nestedFixarrays(1 << 20),
	}
	for name, payload := range nesting {
		t.Run(name, func(t *testing.T) {
			if err := ValidateMessagePack(payload); !errors.Is(err, ErrPayloadStructureTooLarge) {
				t.Fatalf("expected ErrPayloadStructureTooLarge, got %v", err)
			}
		})
	}
}
