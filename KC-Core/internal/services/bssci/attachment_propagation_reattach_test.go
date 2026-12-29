package bssciservices

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/endpoint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
)

// readBackEndpoint is the endpoint table as the background propagation reads
// it back: one endpoint in whatever state the latest decision left it.
type readBackEndpoint struct{ endpoint models.EndPoint }

func (r readBackEndpoint) GetByID(context.Context, int64, int64) (*models.EndPoint, error) {
	endpoint := r.endpoint
	return &endpoint, nil
}

// detachRecorder records the endpoints it was asked to send detPrp for.
type detachRecorder struct {
	idleStations
	mu   sync.Mutex
	sent []bssci.PropagatedEndpoint
}

func (r *detachRecorder) SendDetachPropagateToAll(endpoint bssci.PropagatedEndpoint) []error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, endpoint)
	return nil
}

func (r *detachRecorder) detached() []bssci.PropagatedEndpoint {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]bssci.PropagatedEndpoint(nil), r.sent...)
}

func propagateDetachOf(t *testing.T, readBack models.EndPoint) []bssci.PropagatedEndpoint {
	t.Helper()
	stations := &detachRecorder{}
	work := NewBackgroundWork()
	propagation, err := NewAttachmentPropagation(stations, readBackEndpoint{endpoint: readBack}, fixedSessionKeys{}, NewStationReach(models.NetworkKeyAllStations), discardedEvents{}, work,
		clock.SystemClock{}, logger.NewNop())
	require.NoError(t, err)
	detached := readBack
	propagation.PropagateDetach(testutil.TestContext(), readBack.TenantID, &detached)
	require.NoError(t, work.Stop(testutil.TestContext()))
	return stations.detached()
}

// BSSCI §5.9: an endpoint detached and attached again before its detachment
// reached the base stations holds the attachment; no station is sent detPrp,
// which would detach it there.
func TestPropagateDetachSendsNothingForAnEndpointAttachedAgain(t *testing.T) {
	reattachedAt := time.Now().UTC()
	reattached := models.EndPoint{ID: 7, TenantID: 3, AttachmentChangedAt: &reattachedAt}
	reattached.EpStatus = bssci.EndpointStatusAttached

	assert.Empty(t, propagateDetachOf(t, reattached))
}

func TestPropagateDetachSendsTheDetachmentThatStands(t *testing.T) {
	detachedAt := time.Now().UTC()
	detached := models.EndPoint{ID: 7, TenantID: 3, AttachmentChangedAt: &detachedAt}
	detached.EpStatus = endpoint.EndpointStatusDetached

	sent := propagateDetachOf(t, detached)

	require.Len(t, sent, 1)
	assert.Equal(t, &detachedAt, sent[0].DecidedAt)
}
