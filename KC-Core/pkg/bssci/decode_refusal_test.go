package bssci

import (
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vmihailenco/msgpack/v5"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/nettransport/nettransporttest"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// A frame that does not decode is answered with the invalid-format error
// before the connection closes.
func TestConnection_UndecodableFrameIsAnsweredWithInvalidMessageFormat(t *testing.T) {
	server := newSendFailureServer(t, newRecordingLogger())
	server.ctx = testutil.TestContext()
	server.config = &Config{MessageEncoding: EncodingMessagePack}
	serverSide, clientSide := net.Pipe()
	defer func() { _ = clientSide.Close() }()

	frame, err := server.frames.Encode(nettransporttest.AmplifyingMessagePackFrames()["array of nil"])
	require.NoError(t, err)
	answered := make(chan *mioty.Frame, 1)
	go func() {
		defer close(answered)
		if _, err := clientSide.Write(frame); err != nil {
			return
		}
		reply, err := server.frames.Read(clientSide)
		if err == nil {
			answered <- reply
		}
	}()

	server.wg.Add(1)
	server.handleConnection(serverSide, ignoreEstablished)

	reply := <-answered
	require.NotNil(t, reply, "no frame answered the undecodable one")
	var errorMsg map[string]interface{}
	require.NoError(t, msgpack.Unmarshal(reply.Payload, &errorMsg))
	assert.Equal(t, mioty.CmdError, errorMsg["command"])
	assert.EqualValues(t, 0, errorMsg["opId"])
	assert.EqualValues(t, POSIX_EINVAL, errorMsg["code"])
	assert.Equal(t, ResolveErrorMessage(errInvalidMessageFormat), errorMsg["message"])
}
