package bssci_test

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vmihailenco/msgpack/v5"

	bssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// The attPrp a station of another tenant accepts is settled from the recovery
// record the live send path wrote: the owner's attachment is marked
// propagated as it was decided, never under the station's tenant, without
// making that station the endpoint's serving one, and the frame carries the
// fields that were sent (BSSCI §5.8.1).
func TestAttachPropagateCompletionMarksTheAttachmentThatWasSent(t *testing.T) {
	const (
		tenantID      = int64(100)
		servingTenant = int64(7)
		endpointID    = int64(1001)
		epEui         = uint64(0x70B3D5677011150A)
		bsEui         = uint64(0x70B3D59CD00009E6)
		shortAddr     = uint16(0x1505)
		lastPacketCnt = uint32(42)
	)
	decidedAt := time.Date(2027, time.March, 1, 9, 0, 0, 0, time.UTC)

	var modelEUI models.EUI
	binary.BigEndian.PutUint64(modelEUI[:], epEui)
	endpointRepo := &attPrpTestEndpointRepo{endpoints: map[uint64]*models.EndPoint{
		epEui: {ID: endpointID, EUI: modelEUI, TenantID: tenantID},
	}}
	storage := &capturingStorage{miotyMessages: &capturingMIOTYMessageRepo{}, endpointRepo: endpointRepo}
	eventStore := &capturingEventStore{}

	log := logger.NewNop()
	sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver, _ := bssci.CreateTestServices(log, eventStore)
	server := bssci.NewTestServer(log, storage, eventStore, servingTenant,
		sessionSvc, downlinkSvc, statusSvc, connectionSvc, broadcaster, queueSerializer, auditLogger, tenantResolver)

	conn := &attPrpTestConn{}
	session := &bssci.Session{
		ProtocolSessionState: bssci.ProtocolSessionState{
			ID:                "attprp-fields-session",
			BaseStationEUI:    bsEui,
			Encoding:          bssci.EncodingMessagePack,
			HandshakeComplete: true,
			ResolvedTenantID:  servingTenant,
			DbSessionID:       1,
			NetworkApproved:   true,
		},
		Conn:          conn,
		Bidirectional: true,
	}
	server.RegisterSession(session)

	nwkSnKey := []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F, 0x10}
	require.NoError(t, server.SendAttachPropagate(session.ID, bssci.AttachPropagate{
		Endpoint:      bssci.PropagatedEndpoint{EUI: epEui, TenantID: tenantID, ID: endpointID, DecidedAt: &decidedAt},
		NwkSnKey:      nwkSnKey,
		ShAddr:        shortAddr,
		Bidi:          true,
		LastPacketCnt: lastPacketCnt,
	}))

	frames := conn.Frames()
	require.Len(t, frames, 1)
	var sent map[string]interface{}
	require.NoError(t, msgpack.Unmarshal(frames[0][mioty.FrameHeaderSize:], &sent))
	opID, ok := sent["opId"].(int64)
	require.True(t, ok, "opId is encoded as int64, got %T", sent["opId"])
	assert.EqualValues(t, shortAddr, sent["shAddr"])
	assert.EqualValues(t, lastPacketCnt, sent["lastPacketCnt"])

	response := map[string]interface{}{"command": mioty.CmdAttachPropagateResponse, "opId": opID, "result": int64(0)}
	require.NoError(t, server.CallHandleAttachPropagateResponse(session,
		&bssci.Message{Command: mioty.CmdAttachPropagateResponse, OpId: opID, Data: response}, response))

	assert.Equal(t, []attPrpMark{{tenantID: tenantID, endpointID: endpointID, asOf: decidedAt}}, endpointRepo.propagatedMarks,
		"a station of another tenant never becomes serving by completing a propagate")
	assert.Empty(t, eventStore.CapturedEvents(), "a completed propagate raises no event")
}
