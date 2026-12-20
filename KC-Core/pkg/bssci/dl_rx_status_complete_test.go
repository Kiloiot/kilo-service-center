package bssci

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// dlRxStatCmp ends the DL RX status operation: nothing is answered to it, and
// the station's next operation is accepted (BSSCI §5.15.3).
func TestDLRXStatusComplete_EndsTheOperation(t *testing.T) {
	t.Parallel()

	const opID = int64(401)
	env := newDetachTestEnv(t, &Config{MessageEncoding: EncodingJSON}, buildTestEndpoint(TestEpEui01, 1))
	env.session.HandshakeComplete = true
	receive := func(command string, opID int64, fields map[string]interface{}) []map[string]interface{} {
		t.Helper()
		data := map[string]interface{}{"command": command, "opId": opID}
		for name, value := range fields {
			data[name] = value
		}
		env.conn.Mu.Lock()
		before := len(env.conn.SentMessages)
		env.conn.Mu.Unlock()
		require.NoError(t, env.server.handleMessage(env.session, &Message{Command: command, OpId: opID, Data: data}, data))
		env.conn.Mu.Lock()
		defer env.conn.Mu.Unlock()
		return env.conn.SentMessages[before:]
	}

	answers := receive(mioty.CmdDLRxStatus, opID, map[string]interface{}{
		"epEui": TestEpEui01, "rxTime": int64(1234567890), "packetCnt": uint32(42), "dlRxSnr": 15.5, "dlRxRssi": -85.0,
	})
	require.Len(t, answers, 1)
	require.Equal(t, mioty.CmdDLRxStatusResponse, answers[0]["command"], "%v", answers[0])

	assert.Empty(t, receive(mioty.CmdDLRxStatusComplete, opID, nil), "nothing answers a complete message")

	answers = receive(mioty.CmdPing, opID+1, nil)
	require.Len(t, answers, 1)
	assert.Equal(t, mioty.CmdPingResponse, answers[0]["command"])
}
