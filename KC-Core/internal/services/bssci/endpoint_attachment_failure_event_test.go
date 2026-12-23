package bssciservices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	failureEventTestTenant   = int64(77)
	failureEventTestEUI      = "70B3D5677011150A"
	failureEventTestEndpoint = int64(4)
	failureEventWaitBound    = 2 * time.Second
)

var errFailureEventTestPropagate = errors.New("propagate failed")

// failureEventStore reports the context state each failure event was recorded on.
type failureEventStore struct {
	recorded chan error
}

func (s *failureEventStore) CreateEvent(ctx context.Context, event *models.SystemEvent) error {
	if event.EventType == bssci.EventTypeAttachPropagateFailed || event.EventType == bssci.EventTypeDetachPropagateFailed {
		s.recorded <- ctx.Err()
	}
	return ctx.Err()
}

// gatedPropagateSender fails every propagation once the test releases it.
type gatedPropagateSender struct {
	release chan struct{}
}

func (g *gatedPropagateSender) SendAttachPropagateToAll(bssci.AttachPropagate) []error {
	<-g.release
	return []error{errFailureEventTestPropagate}
}

func (g *gatedPropagateSender) SendDetachPropagateToAll(bssci.PropagatedEndpoint) []error {
	<-g.release
	return []error{errFailureEventTestPropagate}
}

func (g *gatedPropagateSender) PropagationTargetCount() int { return 0 }

type failureEventEndpointLookup struct{}

func (failureEventEndpointLookup) EndpointDetachStateUpdate(context.Context, int64, int64, models.EndpointDetachStateParams) error {
	return nil
}

func (failureEventEndpointLookup) TransitionEndpointStatus(context.Context, int64, int64, string) (bool, error) {
	return true, nil
}

func (f failureEventEndpointLookup) RestateEndpointStatus(ctx context.Context, tenantID, endpointID int64, status string) (bool, error) {
	return f.TransitionEndpointStatus(ctx, tenantID, endpointID, status)
}

func (failureEventEndpointLookup) GetByEUI(_ context.Context, tenantID int64, eui []byte) (*models.EndPoint, error) {
	var modelEUI models.EUI
	copy(modelEUI[:], eui)
	return &models.EndPoint{
		ID:       failureEventTestEndpoint,
		TenantID: tenantID,
		EUI:      modelEUI,
		NwkSnKey: []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F, 0x10},
	}, nil
}

func (f failureEventEndpointLookup) GetByID(ctx context.Context, _ int64, tenantID int64) (*models.EndPoint, error) {
	eui := models.EUIFromString(failureEventTestEUI)
	return f.GetByEUI(ctx, tenantID, eui[:])
}

// A propagation failure is recorded even though the request that started the
// operation has already returned and cancelled its context.
func TestEndpointAttachmentFailureEventOutlivesRequestContext(t *testing.T) {
	operations := map[string]func(svc *endpointAttachmentService, ctx context.Context) error{
		bssci.OperationTypeAttach: func(svc *endpointAttachmentService, ctx context.Context) error {
			_, err := svc.AttachEndPoint(ctx, failureEventTestEUI, failureEventTestTenant)
			return err
		},
		bssci.OperationTypeDetach: func(svc *endpointAttachmentService, ctx context.Context) error {
			_, err := svc.DetachEndPoint(ctx, failureEventTestEUI, failureEventTestTenant)
			return err
		},
	}
	for name, start := range operations {
		t.Run(name, func(t *testing.T) {
			store := &failureEventStore{recorded: make(chan error, 1)}
			sender := &gatedPropagateSender{release: make(chan struct{})}
			svc := newAttachmentFixture(t, failureEventEndpointLookup{}, noEndpointCreation{}, sender, fixedSessionKeys{}, store).svc

			requestCtx, finishRequest := context.WithCancel(testutil.TestContext())
			require.NoError(t, start(svc, requestCtx))
			finishRequest()
			close(sender.release)

			select {
			case ctxErr := <-store.recorded:
				require.NoError(t, ctxErr, "the failure event must not be recorded on the cancelled request context")
			case <-time.After(failureEventWaitBound):
				t.Fatalf("no %s failure event was recorded", name)
			}
		})
	}
}

const (
	failureEventForeignSession = "session-of-another-tenant"
	failureEventForeignStation = "70B3D59CD00009BB"
)

// revealingPropagateSender fails as a station of another tenant does: the
// cause names its session and EUI.
type revealingPropagateSender struct{ gatedPropagateSender }

func (r *revealingPropagateSender) SendAttachPropagateToAll(bssci.AttachPropagate) []error {
	<-r.release
	return []error{fmt.Errorf("session %s, base station %s: %w", failureEventForeignSession, failureEventForeignStation, errFailureEventTestPropagate)}
}

// capturedFailureEvents hands over each failure event recorded.
type capturedFailureEvents struct{ recorded chan *models.SystemEvent }

func (c *capturedFailureEvents) CreateEvent(_ context.Context, event *models.SystemEvent) error {
	if event.EventType == bssci.EventTypeAttachPropagateFailed {
		c.recorded <- event
	}
	return nil
}

// The owner's failure event of a propagate names the failure by its catalog
// reason only: a cause naming another tenant's session or station never
// reaches the event.
func TestEndpointAttachmentFailureEventNamesNoSessionOrStation(t *testing.T) {
	events := &capturedFailureEvents{recorded: make(chan *models.SystemEvent, 1)}
	sender := &revealingPropagateSender{gatedPropagateSender{release: make(chan struct{})}}
	svc := newAttachmentFixture(t, failureEventEndpointLookup{}, noEndpointCreation{}, sender, fixedSessionKeys{}, events).svc

	_, err := svc.AttachEndPoint(testutil.TestContext(), failureEventTestEUI, failureEventTestTenant)
	require.NoError(t, err)
	close(sender.release)

	var event *models.SystemEvent
	select {
	case event = <-events.recorded:
	case <-time.After(failureEventWaitBound):
		t.Fatal("no attach propagate failure event was recorded")
	}
	reason := bssci.ResolveErrorMessage(bssci.ErrPropagationBroadcastFailure)
	assert.Contains(t, event.Description, reason)
	for _, leaked := range []string{failureEventForeignSession, failureEventForeignStation} {
		assert.NotContains(t, event.Description, leaked)
		assert.NotContains(t, string(event.Details), leaked)
	}
}

// networkWidePropagateSender fails a propagation sent to every station of a
// radio network that other tenants' stations are part of.
type networkWidePropagateSender struct{ gatedPropagateSender }

func (*networkWidePropagateSender) PropagationTargetCount() int { return 3 }

// allPropagationEvents keeps every event of a propagation.
type allPropagationEvents struct {
	mu     sync.Mutex
	events []*models.SystemEvent
}

func (a *allPropagationEvents) CreateEvent(_ context.Context, event *models.SystemEvent) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, event)
	return nil
}

// The owner's propagation events never count the stations of the shared
// radio network: how many there are tells of other tenants' stations.
func TestPropagationEvents_NeverCountTheNetworksStations(t *testing.T) {
	events := &allPropagationEvents{}
	sender := &networkWidePropagateSender{gatedPropagateSender{release: make(chan struct{})}}
	close(sender.release)
	f := newAttachmentFixture(t, failureEventEndpointLookup{}, noEndpointCreation{}, sender, fixedSessionKeys{}, events)

	_, err := f.svc.AttachEndPoint(testutil.TestContext(), failureEventTestEUI, failureEventTestTenant)
	require.NoError(t, err)
	_, err = f.svc.DetachEndPoint(testutil.TestContext(), failureEventTestEUI, failureEventTestTenant)
	require.NoError(t, err)
	f.wait(t)

	require.Len(t, events.events, 4, "both operations record their start and their failure")
	for _, event := range events.events {
		assert.NotRegexp(t, `(^|\W)3(\W|$)`, event.Description, event.EventType)
		var details map[string]any
		require.NoError(t, json.Unmarshal(event.Details, &details))
		for key, value := range details {
			assert.NotContains(t, strings.ToLower(key), "targetbs", event.EventType)
			assert.NotEqual(t, float64(3), value, "%s detail %s", event.EventType, key)
		}
	}
}
