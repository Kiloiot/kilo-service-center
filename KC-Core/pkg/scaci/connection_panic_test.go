package scaci

import (
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	bsscitest "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci/testutil"
)

func TestRecoverConnection_ConfinesAPanicToItsConnection(t *testing.T) {
	log := bsscitest.NewRecordingLogger()
	server := &Server{logger: log, config: &Config{}}
	serverSide, clientSide := net.Pipe()
	t.Cleanup(func() { _ = clientSide.Close() })

	require.NotPanics(t, func() {
		defer server.recoverConnection(serverSide)
		panic("handler failure")
	})

	logged := log.FilterMessage(LogSCACIConnectionPanicked)
	require.Len(t, logged, 1)
	assert.Equal(t, "ERROR", logged[0].Level)
	assert.Equal(t, serverSide.RemoteAddr().String(), logged[0].FieldMap()["remote"])
}
