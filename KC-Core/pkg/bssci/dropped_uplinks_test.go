package bssci

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

type fixedDisposition IngressDisposition

func (d fixedDisposition) Resolve(context.Context, uint64) (IngressDisposition, error) {
	return IngressDisposition(d), nil
}

type steppingClock struct{ now *time.Time }

func (c steppingClock) Now() time.Time { return *c.now }

const (
	droppedTestEndpoint = uint64(0x0000000000000007)
	droppedTestSpacing  = 5 * time.Second
)

func droppedUplinkFrame(opID int64, packetCnt uint32) map[string]interface{} {
	return map[string]interface{}{
		"command": mioty.CmdULData, "opId": opID, "epEui": droppedTestEndpoint,
		"rxTime": int64(1765900000000000000) + opID, "packetCnt": packetCnt,
		"userData": []byte{1, 2, 3, 4, 5, 6, 7, 8}, "snr": 0.0, "rssi": 0.0,
		"dlOpen": false, "responseExp": false, "dlAck": false,
	}
}

func TestUplinksFromAnUnregisteredEndpointAreAnsweredAndReportedOncePerWindow(t *testing.T) {
	for name, disposition := range map[string]IngressDisposition{
		"no owner":             DispositionDrop,
		"relay not configured": DispositionRelay,
	} {
		t.Run(name, func(t *testing.T) {
			events := &stationEventLog{}
			server, session, conn := newPingServer(t, events)
			server.SetDispositionResolver(fixedDisposition(disposition))
			now := time.Date(2026, time.December, 16, 9, 0, 0, 0, time.UTC)
			server.clock = steppingClock{&now}

			const uplinks = 5
			for i := int64(1); i <= uplinks; i++ {
				frame := droppedUplinkFrame(i, uint32(i))
				require.NoError(t, server.handleULData(session, &Message{Command: mioty.CmdULData, OpId: i, Data: frame}, frame))
				now = now.Add(droppedTestSpacing)
			}
			now = now.Add(droppedUplinkReportWindow)
			frame := droppedUplinkFrame(uplinks+1, uplinks+1)
			require.NoError(t, server.handleULData(session, &Message{Command: mioty.CmdULData, OpId: uplinks + 1, Data: frame}, frame))

			answered := 0
			for i := 0; i < conn.MessageCount(); i++ {
				if frameCommand(conn.GetMessage(i)) == mioty.CmdULDataResponse {
					answered++
				}
			}
			assert.Equal(t, uplinks+1, answered, "every dropped uplink is still answered with ulDataRsp")

			require.Len(t, events.events, 2, "one report at once, the next after the window")
			first, second := events.events[0], events.events[1]
			for _, report := range events.events {
				assert.Equal(t, models.EventTypeEndpointUplinkUnregistered, report.eventType)
				assert.Equal(t, mioty.EUI64(uint64(TestBsEui01)).ToBytes(), report.eui)
				assert.Equal(t, mioty.FormatEUI64(droppedTestEndpoint), report.data[models.EventDetailKeyEpEui])
			}
			assert.Equal(t, 1, first.data[models.EventDetailKeyCount])
			assert.Equal(t, uplinks, second.data[models.EventDetailKeyCount],
				"the second report counts every uplink dropped since the first")
		})
	}
}

// An uplink no radio can carry is refused before it is dropped or relayed.
func TestOversizedUplinkIsRefusedOnEveryRoute(t *testing.T) {
	for name, disposition := range map[string]IngressDisposition{"no owner": DispositionDrop, "relay": DispositionRelay} {
		t.Run(name, func(t *testing.T) {
			events := &stationEventLog{}
			server, session, conn := newPingServer(t, events)
			server.SetDispositionResolver(fixedDisposition(disposition))
			frame := droppedUplinkFrame(1, 1)
			frame["userData"] = make([]byte, mioty.MaxULUserDataBytes+1)

			require.NoError(t, server.handleULData(session, &Message{Command: mioty.CmdULData, OpId: 1, Data: frame}, frame))

			require.Equal(t, 1, conn.MessageCount())
			assert.Equal(t, mioty.CmdError, frameCommand(conn.GetMessage(0)))
			assert.Empty(t, events.events)
		})
	}
}

const (
	droppedTestTenant      = int64(5)
	droppedTestOtherTenant = int64(77)
)

func TestADropEvictingAnotherTenantsPairFilesItsFinalReportUnderThatTenant(t *testing.T) {
	events := &stationEventLog{}
	server, session, _ := newPingServer(t, events)
	server.SetDispositionResolver(fixedDisposition(DispositionDrop))
	now := time.Date(2026, time.December, 16, 9, 0, 0, 0, time.UTC)
	server.clock = steppingClock{&now}
	stations := uint64(maxDroppedUplinkPairs / maxDroppedUplinkPairsPerStation)
	for station := uint64(1); station <= stations; station++ {
		for ep := uint64(0); ep < maxDroppedUplinkPairsPerStation; ep++ {
			server.droppedUplinks.note(droppedUplinkKey{station, ep}, droppedTestOtherTenant, now)
			server.droppedUplinks.note(droppedUplinkKey{station, ep}, droppedTestOtherTenant, now.Add(time.Second))
		}
	}
	now = now.Add(droppedUplinkReportWindow + time.Minute)

	frame := droppedUplinkFrame(1, 1)
	require.NoError(t, server.handleULData(session, &Message{Command: mioty.CmdULData, OpId: 1, Data: frame}, frame))

	require.Len(t, events.events, 2, "the station's own report and the evicted pair's final report")
	for _, event := range events.events {
		if event.eui == mioty.EUI64(uint64(TestBsEui01)).ToBytes() {
			assert.Equal(t, pingTestTenant, event.tenantID)
			continue
		}
		assert.Equal(t, droppedTestOtherTenant, event.tenantID, "the evicted pair belongs to another tenant's station")
	}
}
