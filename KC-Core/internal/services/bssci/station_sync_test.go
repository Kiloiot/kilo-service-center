package bssciservices

import (
	"errors"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pkgbssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/propagation"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	syncTenant      = int64(100)
	syncOtherTenant = int64(200)
)

var errSyncRefused = errors.New("the station refused the endpoint")

func syncEndpoint(id int64, status string) *models.EndPoint {
	decided := workDecidedAt
	return &models.EndPoint{
		ID: id, TenantID: syncTenant, EUI: models.EUI{0, 0, 0, 0, 0, 0, byte(id >> 8), byte(id)}, Bidi: true,
		EpStatus: status, AttachmentChangedAt: &decided, SetupNumber: 1, SessionNumber: 2, HasSession: true, RulesStatus: models.RulesPrevious,
	}
}

func syncStation(id string, databaseID int64, tenantID int64) propagation.BaseStationSession {
	return propagation.BaseStationSession{ID: id, DatabaseSessionID: databaseID, TenantID: tenantID}
}

// answering makes the sender's station confirm every attPrp it takes, as an attPrpRsp does.
func answering(env *propagationTestEnv, databaseIDs map[string]int64) {
	env.sender.answered = func(sessionID string, endpoint *models.EndPoint) {
		env.repo.confirmedBy(databaseIDs[sessionID], heldBy(endpoint))
	}
}

func sentIDs(sender *mockAttachPropagateSender) []int64 {
	var ids []int64
	for _, call := range sender.calls {
		ids = append(ids, call.endpoint.ID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// Endpoint 501 is on page two: it is sent once, also when an endpoint of page one is deleted while the pages are read.
func TestReconcileSendsEveryEndpointOfEveryPageEvenWhenOneIsDeletedMeanwhile(t *testing.T) {
	endpoints := make([]*models.EndPoint, 0, reconcilePageSize+1)
	for id := int64(1); id <= reconcilePageSize+1; id++ {
		endpoints = append(endpoints, syncEndpoint(id, models.EndpointStatusAttached))
	}
	env := newPropagationTestEnv(t, endpoints...)
	env.repo.onPage = func(afterID int64) {
		if afterID != 0 {
			return
		}
		kept := env.repo.endpoints[:0]
		for _, endpoint := range env.repo.endpoints {
			if endpoint.ID != 3 {
				kept = append(kept, endpoint)
			}
		}
		env.repo.endpoints = kept
	}

	require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), syncStation("station", 1, syncTenant), nil))

	sent := sentIDs(env.sender)
	assert.Contains(t, sent, int64(reconcilePageSize+1), "the endpoint on page two is sent")
	assert.Equal(t, reconcilePageSize+1, len(sent), "page one was sent as it was read, and nothing of page two was skipped")
	assert.Equal(t, []int{reconcilePageSize, 1}, env.repo.pageSizes[:2], "the second page holds the 501st endpoint")
}

// A reconcile that fails halfway is repeated: what the station answered is not sent again, what is left is.
func TestReconcileThatFailsHalfwayIsRepeatedWithoutSendingWhatWasAnswered(t *testing.T) {
	env := newPropagationTestEnv(t,
		syncEndpoint(1, models.EndpointStatusAttached), syncEndpoint(2, models.EndpointStatusAttached),
		syncEndpoint(3, models.EndpointStatusAttached), syncEndpoint(4, models.EndpointStatusAttached))
	answering(env, map[string]int64{"station": 5})
	env.sender.refused = map[int64]error{3: errSyncRefused}
	station := syncStation("station", 5, syncTenant)

	err := env.service.ReconcileBaseStation(testutil.TestContext(), station, nil)
	require.ErrorIs(t, err, errSyncRefused)
	assert.Equal(t, []int64{1, 2, 4}, sentIDs(env.sender), "one refused endpoint holds back none of the others")

	env.sender.calls = nil
	env.sender.refused = nil
	station.Resumed = true
	require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), station, nil))
	assert.Equal(t, []int64{3}, sentIDs(env.sender), "the repeat sends only what is left")
}

// A permanently refused endpoint is tried once per reconciliation: no retry loop, and the rest is done.
func TestReconcileTriesAPermanentlyRefusedEndpointOncePerReconciliation(t *testing.T) {
	env := newPropagationTestEnv(t, syncEndpoint(1, models.EndpointStatusAttached), syncEndpoint(2, models.EndpointStatusAttached))
	var attempts int
	env.sender.refused = map[int64]error{1: errSyncRefused}
	env.repo.onPage = func(int64) { attempts++ }

	err := env.service.ReconcileBaseStation(testutil.TestContext(), syncStation("station", 6, syncTenant), nil)

	require.ErrorIs(t, err, errSyncRefused)
	assert.Equal(t, 1, attempts, "the listing is read once and the refused endpoint is not retried in place")
	assert.Equal(t, []int64{2}, sentIDs(env.sender))
}

// A failed read of the candidates ends the reconciliation with the error.
func TestReconcileReportsAFailedRead(t *testing.T) {
	env := newPropagationTestEnv(t, syncEndpoint(1, models.EndpointStatusAttached))
	env.repo.failListing = errSyncRefused

	err := env.service.ReconcileBaseStation(testutil.TestContext(), syncStation("station", 7, syncTenant), nil)

	require.ErrorIs(t, err, errSyncRefused)
	assert.Empty(t, env.sender.calls)
}

// After a full restart the table is all that is known: a station that confirmed an endpoint is not sent it
// again, one that did not is, and an endpoint attached while the service center was down is sent.
func TestReconcileAfterARestartReadsWhatWasConfirmedFromTheTable(t *testing.T) {
	confirmed := syncEndpoint(1, models.EndpointStatusAttached)
	lost := syncEndpoint(2, models.EndpointStatusAttached)
	env := newPropagationTestEnv(t, confirmed, lost)
	env.repo.stationHolds(8, heldBy(confirmed))
	restarted := newPropagationTestEnv(t, confirmed, lost)
	restarted.repo.held = env.repo.held
	restarted.repo.synchronized = env.repo.synchronized
	station := syncStation("station-after-restart", 8, syncTenant)
	station.Resumed = true

	require.NoError(t, restarted.service.ReconcileBaseStation(testutil.TestContext(), station, nil))

	assert.Equal(t, []int64{2}, sentIDs(restarted.sender), "nothing is sent twice without need, nothing is forgotten")
}

// What is in flight on the session is not sent again.
func TestReconcileDoesNotSendWhatIsAlreadyInFlight(t *testing.T) {
	inFlight := syncEndpoint(1, models.EndpointStatusAttached)
	env := newPropagationTestEnv(t, inFlight, syncEndpoint(2, models.EndpointStatusAttached))
	env.sender.open = []pkgbssci.OpenPropagation{openFor(models.DecisionAttached, inFlight)}

	require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), syncStation("station", 9, syncTenant), nil))

	assert.Equal(t, []int64{2}, sentIDs(env.sender))
}

func preAttached(id int64, rules models.RulesStatus) *models.EndPoint {
	endpoint := syncEndpoint(id, models.EndpointStatusAttached)
	endpoint.PreAttach = true
	endpoint.RulesStatus = rules
	return endpoint
}

func scopedEnv(t *testing.T, scope models.NetworkKeyScope, endpoints ...*models.EndPoint) *propagationTestEnv {
	env := newPropagationTestEnv(t, endpoints...)
	env.service.reach = NewStationReach(scope)
	return env
}

// The scope decides who gets the permanent key of a pre-attached endpoint on the new rules: with two companies,
// the owner's station gets it under both scopes and the other company's station only under all_stations.
func TestNetworkKeyScopeDecidesWhichCompaniesStationsGetAPreAttachedEndpoint(t *testing.T) {
	cases := map[models.NetworkKeyScope]map[int64][]int64{
		models.NetworkKeyAllStations:   {syncTenant: {1}, syncOtherTenant: {1}},
		models.NetworkKeyOwnerStations: {syncTenant: {1}, syncOtherTenant: nil},
	}
	for scope, expected := range cases {
		t.Run(string(scope), func(t *testing.T) {
			for stationTenant, want := range expected {
				env := scopedEnv(t, scope, preAttached(1, models.RulesActive))
				require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), syncStation("station", 10, stationTenant), nil))
				assert.Equal(t, want, sentIDs(env.sender), "station of company %d", stationTenant)
			}
		})
	}
}

// A station that already holds the key and is no longer to is sent a detach, and only then.
func TestNarrowingTheScopeDetachesTheEndpointFromAForeignStationThatHoldsIt(t *testing.T) {
	endpoint := preAttached(1, models.RulesActive)
	env := scopedEnv(t, models.NetworkKeyOwnerStations, endpoint)
	env.repo.stationHolds(11, heldBy(endpoint))
	station := syncStation("foreign-station", 11, syncOtherTenant)
	station.Resumed = true

	require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), station, nil))

	assert.Empty(t, env.sender.calls)
	assert.Equal(t, []uint64{endpoint.EUI.ToUint64()}, detachedEUIs(env.sender))
}

// The previous rules send every station the same endpoints whatever the scope: the scope does not touch them.
func TestPreviousRulesSendTheSameEndpointsWhateverTheScope(t *testing.T) {
	sets := map[models.NetworkKeyScope][]int64{}
	for _, scope := range []models.NetworkKeyScope{models.NetworkKeyAllStations, models.NetworkKeyOwnerStations} {
		env := scopedEnv(t, scope, preAttached(1, models.RulesPrevious), preAttached(2, models.RulesDraining),
			syncEndpoint(3, models.EndpointStatusAttached))
		require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), syncStation("station", 12, syncOtherTenant), nil))
		sets[scope] = sentIDs(env.sender)
	}
	assert.Equal(t, []int64{1, 2, 3}, sets[models.NetworkKeyOwnerStations])
	assert.Equal(t, sets[models.NetworkKeyAllStations], sets[models.NetworkKeyOwnerStations])
}

// A first synchronization of a station of unknown state that breaks off after page one, with one answer
// already confirmed, leaves the state unknown: the next one still sends the detachments of the pages not reached.
func TestABrokenOffFirstSynchronizationIsRepeatedInFull(t *testing.T) {
	endpoints := []*models.EndPoint{syncEndpoint(1, models.EndpointStatusAttached)}
	for id := int64(2); id <= 3*reconcilePageSize; id++ {
		endpoints = append(endpoints, syncEndpoint(id, models.EndpointStatusDetached))
	}
	env := newPropagationTestEnv(t, endpoints...)
	answering(env, map[string]int64{"station": 40})
	env.repo.onPage = func(afterID int64) {
		if afterID != 0 {
			env.repo.failListing = errSyncRefused
		}
	}
	station := syncStation("station", 40, syncTenant)
	station.Resumed = true

	require.Error(t, env.service.ReconcileBaseStation(testutil.TestContext(), station, nil))
	require.Equal(t, []int64{1}, sentIDs(env.sender), "one endpoint was sent and confirmed before the break")
	env.repo.failListing, env.repo.onPage = nil, nil
	env.sender.detaches = nil

	require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), station, nil))

	assert.Len(t, env.sender.detaches, 3*reconcilePageSize-1, "every detached endpoint, also those of the pages the first pass did not reach")
}

// answeringDetaches makes the station confirm every detPrp it takes, as a detPrpRsp does.
func answeringDetaches(env *propagationTestEnv, databaseID int64, endpoints []*models.EndPoint) {
	env.sender.detachAnswered = func(_ string, eui uint64) {
		for _, endpoint := range endpoints {
			if endpoint.EUI.ToUint64() == eui {
				env.repo.confirmedBy(databaseID, confirmedAs(endpoint, models.DecisionDetached))
			}
		}
	}
}

// The state of a resumed station becomes known only in a run that has nothing left to send: a detach the station
// refuses in the first synchronization is sent again and only that one, and a confirmed one is not.
func TestARefusedDetachOfTheFirstSynchronizationIsSentAgainUntilConfirmed(t *testing.T) {
	endpoints := []*models.EndPoint{syncEndpoint(1, models.EndpointStatusDetached), syncEndpoint(2, models.EndpointStatusDetached)}
	env := newPropagationTestEnv(t, endpoints...)
	answeringDetaches(env, 41, endpoints)
	env.sender.refusedDetach = map[uint64]error{endpoints[1].EUI.ToUint64(): errSyncRefused}
	station := syncStation("station", 41, syncTenant)
	station.Resumed = true
	ctx := testutil.TestContext()
	known := func() bool {
		known, err := env.repo.StationStateKnown(ctx, 41)
		require.NoError(t, err)
		return known
	}

	require.Error(t, env.service.ReconcileBaseStation(ctx, station, nil))
	assert.False(t, known(), "a refused detach keeps the state unknown")

	env.sender.detaches, env.sender.refusedDetach = nil, nil
	require.NoError(t, env.service.ReconcileBaseStation(ctx, station, nil))
	assert.Equal(t, []uint64{endpoints[1].EUI.ToUint64()}, detachedEUIs(env.sender), "only the refused detach is sent again")
	assert.False(t, known(), "a run that sent something does not make the state known")

	env.sender.detaches = nil
	require.NoError(t, env.service.ReconcileBaseStation(ctx, station, nil))
	assert.Empty(t, env.sender.detaches)
	assert.True(t, known(), "a run with nothing left to send makes it known")
}

// An endpoint removed while the station was away is still detached there.
func TestAnEndpointRemovedWhileTheStationWasAwayIsDetachedThere(t *testing.T) {
	env := newPropagationTestEnv(t)
	gone := models.EUI{0, 0, 0, 0, 0, 0, 9, 9}
	env.repo.removed = map[int64][]models.RemovedStationEndpoint{12: {{EUI: gone, TenantID: syncTenant}}}
	env.repo.stationHolds(12)
	station := syncStation("station", 12, syncTenant)
	station.Resumed = true

	require.NoError(t, env.service.ReconcileBaseStation(testutil.TestContext(), station, nil))

	assert.Equal(t, []uint64{gone.ToUint64()}, detachedEUIs(env.sender))
}

// A detach that a later attachment made needless was not sent, so it neither counts as a failure nor keeps the state of the station unknown.
func TestASupersededDetachIsNeitherSentNorFailed(t *testing.T) {
	endpoint := syncEndpoint(1, models.EndpointStatusDetached)
	env := newPropagationTestEnv(t, endpoint)
	env.sender.refusedDetach = map[uint64]error{endpoint.EUI.ToUint64(): pkgbssci.ErrDetachSuperseded}
	station := syncStation("station", 43, syncTenant)
	station.Resumed = true
	ctx := testutil.TestContext()

	require.NoError(t, env.service.ReconcileBaseStation(ctx, station, nil))

	known, err := env.repo.StationStateKnown(ctx, 43)
	require.NoError(t, err)
	assert.True(t, known)
}
