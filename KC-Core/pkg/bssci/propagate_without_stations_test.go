package bssci

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
)

const (
	stationlessDefaultTenant = int64(1)
	stationlessOwnerTenant   = int64(4)
	stationlessEndpointEUI   = uint64(0x70B3D56770111505)
)

// stationlessServer is a server with no base station connected.
func stationlessServer() (*Server, *recordingEventStore) {
	events := &recordingEventStore{}
	return &Server{
		clock:           clock.SystemClock{},
		logger:          logger.NewNop(),
		eventStore:      events,
		sessions:        newSessionRegistry(),
		defaultTenantID: stationlessDefaultTenant,
		orgResolver:     unresolvedOrganizations{},
	}, events
}

var propagationsToAllStations = map[string]func(*Server, PropagatedEndpoint) []error{
	"detPrp": func(s *Server, endpoint PropagatedEndpoint) []error { return s.SendDetachPropagateToAll(endpoint) },
	"attPrp": func(s *Server, endpoint PropagatedEndpoint) []error {
		return s.SendAttachPropagateToAll(AttachPropagate{Endpoint: endpoint, NwkSnKey: make([]byte, 16), ShAddr: 1, Bidi: true})
	},
}

// BSSCI §5.8-§5.9, multi-tenant roaming: a propagation no base station can
// receive fails, and its failure event, which names the endpoint, is
// recorded for the tenant that owns the endpoint, never for the server's
// default tenant.
func TestPropagationWithoutStationsIsRecordedForTheEndpointOwner(t *testing.T) {
	for name, propagate := range propagationsToAllStations {
		t.Run(name, func(t *testing.T) {
			server, events := stationlessServer()

			require.Len(t, propagate(server, PropagatedEndpoint{EUI: stationlessEndpointEUI, TenantID: stationlessOwnerTenant, ID: 1}), 1,
				"no base station received the propagation")

			require.Len(t, events.created, 1)
			assert.Equal(t, strconv.FormatInt(stationlessOwnerTenant, 10), events.created[0].TenantID)
		})
	}
}

// An endpoint no tenant owns has no one to tell: the propagation still fails,
// and no tenant is shown its EUI.
func TestPropagationWithoutStationsOfAnUnownedEndpointRecordsNoEvent(t *testing.T) {
	for name, propagate := range propagationsToAllStations {
		t.Run(name, func(t *testing.T) {
			server, events := stationlessServer()

			require.Len(t, propagate(server, PropagatedEndpoint{EUI: stationlessEndpointEUI}), 1, "no base station received the propagation")

			assert.Empty(t, events.created)
		})
	}
}
