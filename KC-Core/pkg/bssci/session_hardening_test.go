package bssci

import (
	"context"
	"encoding/binary"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/basestation"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

const hardeningTestEstablishment = 300 * time.Millisecond

var errStationNotRegistered = errors.New("base station not registered")

// refusingStationRegistry refuses every base station and counts the
// last-seen writes the server attempts anyway.
type refusingStationRegistry struct {
	lastSeenWrites atomic.Int32
}

func (*refusingStationRegistry) GetBaseStationGlobal(context.Context, [8]byte) (*basestation.BaseStation, error) {
	return nil, errStationNotRegistered
}

func (*refusingStationRegistry) RegisterConnection(context.Context, *Session, *basestation.BaseStation) error {
	return nil
}

func (*refusingStationRegistry) DisconnectBaseStationIfCurrent(context.Context, [8]byte, string) error {
	return nil
}

func (r *refusingStationRegistry) UpdateLastSeen(context.Context, [8]byte) error {
	r.lastSeenWrites.Add(1)
	return nil
}

// heldStationRegistry holds the first last-seen write until release is
// closed and records how many writes ran at the same time.
type heldStationRegistry struct {
	interopConnectionService
	writes, inFlight, maxInFlight atomic.Int32
	firstStarted, release         chan struct{}
}

func (r *heldStationRegistry) UpdateLastSeen(context.Context, [8]byte) error {
	running := r.inFlight.Add(1)
	defer r.inFlight.Add(-1)
	for {
		peak := r.maxInFlight.Load()
		if running <= peak || r.maxInFlight.CompareAndSwap(peak, running) {
			break
		}
	}
	if r.writes.Add(1) == 1 {
		close(r.firstStarted)
		<-r.release
	}
	return nil
}

const hardeningClaimedEUI = uint64(0x70B3D59CD00009E6)

func TestRefusedConnectionDoesNotMarkTheClaimedStationSeen(t *testing.T) {
	registry := &refusingStationRegistry{}
	h := startInteropServerWithRegistry(t, EncodingJSON, registry, nil)

	h.writeFrame(connectPayload("1.0.0", hardeningClaimedEUI))
	require.Equal(t, mioty.CmdError, frameCommand(h.readFrame()))
	h.writeFrame(map[string]interface{}{"command": mioty.CmdErrorAck, "opId": int64(0)})
	h.expectClosed()
	h.server.wg.Wait()

	assert.Zero(t, registry.lastSeenWrites.Load(),
		"a refused connection must not record the station it claimed as seen")
}

func TestEstablishedSessionCoalescesLastSeenWrites(t *testing.T) {
	registry := &heldStationRegistry{firstStarted: make(chan struct{}), release: make(chan struct{})}
	h := startInteropServerWithSetup(t, EncodingJSON, func(server *Server) {
		server.connectionRegistry = registry
		server.config.StatusRequestInitialDelay = interopIODeadline * interopQuietStatusFactor
	})
	h.writeFrame(connectPayload("1.0.0", hardeningClaimedEUI))
	require.Equal(t, mioty.CmdConnectResponse, frameCommand(h.readFrame()))
	h.writeFrame(map[string]interface{}{"command": mioty.CmdConnectComplete, "opId": int64(0)})

	const frames = 200
	for opID := int64(1); opID <= frames; opID++ {
		h.writeFrame(map[string]interface{}{"command": mioty.CmdPing, "opId": opID})
		require.Equal(t, mioty.CmdPingResponse, frameCommand(h.readFrame()))
		h.writeFrame(map[string]interface{}{"command": mioty.CmdPingComplete, "opId": opID})
	}
	h.writeFrame(map[string]interface{}{"command": mioty.CmdPing, "opId": int64(frames + 1)})
	require.Equal(t, mioty.CmdPingResponse, frameCommand(h.readFrame()), "every earlier frame has been handled")
	select {
	case <-registry.firstStarted:
	case <-time.After(interopIODeadline):
		t.Fatal("an established session must record that its station was heard")
	}
	close(registry.release)
	h.server.cancel()
	_ = h.conn.Close()
	<-h.done
	h.server.wg.Wait()

	assert.Equal(t, int32(1), registry.maxInFlight.Load(), "at most one last-seen write runs at a time")
	assert.Equal(t, int32(2), registry.writes.Load(),
		"frames that arrive while a write runs are folded into one follow-up write")
}

func TestRefusedConnectionCannotOutliveTheEstablishmentDeadline(t *testing.T) {
	const establishment = hardeningTestEstablishment
	h := startInteropServerWithConfig(t, EncodingJSON, func(cfg *Config) {
		cfg.ConnectionEstablishmentTimeout = establishment
		cfg.OperationAckTimeout = establishment
	})

	start := time.Now()
	h.writeFrame(map[string]interface{}{"command": mioty.CmdPing, "opId": int64(1)})
	require.Equal(t, mioty.CmdError, frameCommand(h.readFrame()))

	// Keep the connection busy with frames that each used to re-arm the ack wait.
	for opID := int64(2); time.Since(start) < 4*establishment; opID++ {
		if !h.tryWrite(map[string]interface{}{"command": mioty.CmdPing, "opId": opID}, establishment/4) {
			break
		}
	}
	h.expectClosed()
	assert.Less(t, time.Since(start), 3*establishment,
		"traffic before the connect completes must not extend the establishment deadline")
}

func TestTooManyOpenOperationsClosesTheSession(t *testing.T) {
	h := startInteropServerWithSetup(t, EncodingJSON, func(server *Server) {
		server.config.StatusRequestInitialDelay = interopIODeadline * interopQuietStatusFactor
	})
	h.writeFrame(connectPayload("1.0.0", hardeningClaimedEUI))
	require.Equal(t, mioty.CmdConnectResponse, frameCommand(h.readFrame()))
	h.writeFrame(map[string]interface{}{"command": mioty.CmdConnectComplete, "opId": int64(0)})

	for opID := int64(1); opID <= maxOpenSessionOperations; opID++ {
		h.writeFrame(map[string]interface{}{"command": mioty.CmdPing, "opId": opID})
		require.Equal(t, mioty.CmdPingResponse, frameCommand(h.readFrame()))
	}
	h.writeFrame(map[string]interface{}{"command": mioty.CmdPing, "opId": int64(maxOpenSessionOperations + 1)})
	errFrame := h.readFrame()
	require.Equal(t, mioty.CmdError, frameCommand(errFrame))
	assert.Equal(t, ResolveErrorMessage(errTooManyOpenOperations), errFrame["message"])
	h.expectClosed()
}

// tryWrite writes one frame and drains whatever the service center answers
// within wait, reporting false once it has closed the connection.
func (h *interopHarness) tryWrite(payload map[string]interface{}, wait time.Duration) bool {
	raw, err := encodeMessage(payload, h.encoding)
	require.NoError(h.t, err)
	header := make([]byte, mioty.FrameHeaderSize)
	copy(header[:8], mioty.MIOTYFrameIdentifier[:])
	binary.LittleEndian.PutUint32(header[8:], uint32(len(raw)))
	if err := h.conn.SetDeadline(time.Now().Add(wait)); err != nil {
		return false
	}
	if _, err := h.conn.Write(append(header, raw...)); err != nil {
		return isTimeout(err)
	}
	drain := make([]byte, 4096)
	for {
		if _, err := h.conn.Read(drain); err != nil {
			return isTimeout(err)
		}
	}
}

func isTimeout(err error) bool {
	var netErr interface{ Timeout() bool }
	return errors.As(err, &netErr) && netErr.Timeout()
}

// panickingStationRegistry panics while the connect is admitted.
type panickingStationRegistry struct{ interopConnectionService }

func (panickingStationRegistry) GetBaseStationGlobal(context.Context, [8]byte) (*basestation.BaseStation, error) {
	panic("registry failure")
}

func TestHandlerPanicEndsOnlyItsConnection(t *testing.T) {
	log := newRecordingLogger()
	h := startInteropServerWithSetup(t, EncodingJSON, func(server *Server) {
		server.connectionRegistry = panickingStationRegistry{}
		server.logger = log
	})

	h.writeFrame(connectPayload("1.0.0", hardeningClaimedEUI))
	h.expectClosed()
	<-h.done

	assert.Len(t, entriesWithMessage(log, LogBSSCIConnectionPanicked), 1)
}
