package bssci

import (
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vmihailenco/msgpack/v5"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

const peerControlledOpID = "attacker-chosen-text"

// A malformed opId is logged by its type; the peer's text never reaches the log.
func TestConnection_InvalidOpIDIsLoggedByTypeOnly(t *testing.T) {
	log := newRecordingLogger()
	server := newSendFailureServer(t, log)
	server.ctx = testutil.TestContext()
	server.config = &Config{MessageEncoding: EncodingMessagePack}
	serverSide, clientSide := net.Pipe()
	defer func() { _ = clientSide.Close() }()

	payload, err := msgpack.Marshal(map[string]interface{}{"command": "con", "opId": peerControlledOpID})
	require.NoError(t, err)
	frame, err := server.frames.Encode(payload)
	require.NoError(t, err)
	go func() {
		if _, err := clientSide.Write(frame); err != nil {
			return
		}
		_, _ = server.frames.Read(clientSide)
		_ = clientSide.Close()
	}()

	server.wg.Add(1)
	server.handleConnection(serverSide, ignoreEstablished)

	logged := entriesWithMessage(log, LogBSSCIInvalidOpIDType)
	require.Len(t, logged, 1)
	assert.Equal(t, "string", logged[0].fields["type"])
	for _, value := range logged[0].fields {
		assert.NotEqual(t, peerControlledOpID, value)
	}
}
