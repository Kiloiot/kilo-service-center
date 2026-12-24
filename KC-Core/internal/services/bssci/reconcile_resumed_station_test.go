package bssciservices

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pkgbssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/endpoint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/propagation"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	reconcileTenant             = int64(100)
	reconcileDetachedWhileAway  = uint64(0x70B3D56770111505)
	reconcileDetachedBeforehand = uint64(0x70B3D56770111506)
	reconcileNeverAttached      = uint64(0x70B3D56770111507)
	reconcileAttached           = uint64(0x70B3D56770111508)
	reconcileAttachedWhileAway  = uint64(0x70B3D56770111509)
	reconcileAttachedUnrecorded = uint64(0x70B3D5677011150A)
)

func reconcileEndpoint(id int64, eui uint64, epStatus string) *models.EndPoint {
	return &models.EndPoint{ID: id, TenantID: reconcileTenant, EUI: models.EUI(mioty.EUI64(eui).ToBytes()), EpStatus: epStatus, Bidi: true}
}

// heldBy is the attachment a station confirmed for the endpoint as it stands now.
func heldBy(endpoint *models.EndPoint) models.StationAttachment {
	return confirmedAs(endpoint, models.DecisionAttached)
}

// BSSCI §3, §5.9: a station that resumes its session kept the endpoints it
// confirmed, so it is sent detPrp for each one the service center detached
// while it was away. A session that never held the endpoint, or was sent the
// detachment when it was decided, is not sent it again.
func TestReconcileSendsAResumedStationOnlyTheDetachmentsItMissed(t *testing.T) {
	detachedWhileAway := reconcileEndpoint(1, reconcileDetachedWhileAway, endpoint.EndpointStatusDetached)
	detachedBeforehand := reconcileEndpoint(2, reconcileDetachedBeforehand, endpoint.EndpointStatusDetached)
	neverAttached := reconcileEndpoint(3, reconcileNeverAttached, endpoint.EndpointStatusDetached)
	attached := reconcileEndpoint(4, reconcileAttached, pkgbssci.EndpointStatusAttached)
	env := newPropagationTestEnv(t, detachedWhileAway, detachedBeforehand, neverAttached, attached)
	const stationAway, stationStayed, stationNew = int64(11), int64(12), int64(13)
	env.repo.stationHolds(stationAway, heldBy(detachedWhileAway), heldBy(attached))
	env.repo.stationHolds(stationStayed, confirmedAs(detachedBeforehand, models.DecisionDetached), heldBy(attached))
	stations := []propagation.BaseStationSession{
		{ID: "station-away", DatabaseSessionID: stationAway, TenantID: reconcileTenant, Resumed: true},
		{ID: "station-stayed", DatabaseSessionID: stationStayed, TenantID: reconcileTenant, Resumed: true},
		{ID: "station-new", DatabaseSessionID: stationNew, TenantID: reconcileTenant},
	}

	for _, station := range stations {
		require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), station, nil))
	}

	detached := map[string][]uint64{}
	for _, call := range env.sender.detaches {
		detached[call.sessionID] = append(detached[call.sessionID], call.endpointEUI)
	}
	assert.Equal(t, map[string][]uint64{"station-away": {reconcileDetachedWhileAway}}, detached,
		"only the station that held the endpoint is sent its detachment")
	assert.Equal(t, map[string][]int64{"station-new": {4}}, attachedBySession(env.sender),
		"only the new session lacks the attached endpoint")
}

// BSSCI §3, §5.8: a resumed station kept what it confirmed and is sent attPrp
// only for the decisions it lacks: an endpoint attached while it was away, or
// attached again in a new setup; a session that confirmed nothing yet lacks all.
func TestReconcileSendsAResumedStationOnlyTheAttachmentsItMissed(t *testing.T) {
	held := reconcileEndpoint(4, reconcileAttached, pkgbssci.EndpointStatusAttached)
	missed := reconcileEndpoint(5, reconcileAttachedWhileAway, pkgbssci.EndpointStatusAttached)
	reattached := reconcileEndpoint(6, reconcileAttachedUnrecorded, pkgbssci.EndpointStatusAttached)
	env := newPropagationTestEnv(t, held, missed, reattached)
	before := *reattached
	before.SetupNumber = reattached.SetupNumber + 1
	const stationResumed, stationNew = int64(21), int64(22)
	env.repo.stationHolds(stationResumed, heldBy(held), heldBy(&before))
	stations := []propagation.BaseStationSession{
		{ID: "station-resumed", DatabaseSessionID: stationResumed, TenantID: reconcileTenant, Resumed: true},
		{ID: "station-resumed-nothing-recorded", DatabaseSessionID: 23, TenantID: reconcileTenant, Resumed: true},
		{ID: "station-new", DatabaseSessionID: stationNew, TenantID: reconcileTenant},
	}

	for _, station := range stations {
		require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), station, nil))
	}

	assert.Equal(t, map[string][]int64{
		"station-resumed":                  {5, 6},
		"station-resumed-nothing-recorded": {4, 5, 6},
		"station-new":                      {4, 5, 6},
	}, attachedBySession(env.sender))
}

// attachedBySession lists the endpoints each station was sent attPrp for.
func attachedBySession(sender *mockAttachPropagateSender) map[string][]int64 {
	attached := map[string][]int64{}
	for _, call := range sender.calls {
		attached[call.sessionID] = append(attached[call.sessionID], call.endpoint.ID)
	}
	return attached
}

// A resumed session with nothing recorded may hold any endpoint: every detachment is sent, none it may still hold is missed.
func TestReconcileSendsAResumedStationWithNothingRecordedEveryDetachment(t *testing.T) {
	env := newPropagationTestEnv(t,
		reconcileEndpoint(1, reconcileDetachedWhileAway, endpoint.EndpointStatusDetached),
		reconcileEndpoint(3, reconcileNeverAttached, endpoint.EndpointStatusDetached),
	)

	require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(),
		propagation.BaseStationSession{ID: "station-legacy", DatabaseSessionID: 31, TenantID: reconcileTenant, Resumed: true}, nil))

	assert.ElementsMatch(t, []uint64{reconcileDetachedWhileAway, reconcileNeverAttached}, detachedEUIs(env.sender))
}

func detachedEUIs(sender *mockAttachPropagateSender) []uint64 {
	var euis []uint64
	for _, call := range sender.detaches {
		euis = append(euis, call.endpointEUI)
	}
	return euis
}
