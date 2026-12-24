package bssciservices

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	pkgbssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

var workDecidedAt = time.Date(2027, time.March, 1, 9, 0, 0, 0, time.UTC)

func workEndpoint(id int64, status string) *models.EndPoint {
	decided := workDecidedAt
	return &models.EndPoint{ID: id, EpStatus: status, AttachmentChangedAt: &decided, SetupNumber: 1, SessionNumber: 2}
}

func confirmedAs(endpoint *models.EndPoint, decision models.AttachmentDecision) models.StationAttachment {
	return models.StationAttachment{
		EndpointID: ptr(endpoint.ID), Decision: decision, DecidedAt: endpoint.AttachmentChangedAt,
		SetupNumber: endpoint.SetupNumber, SessionNumber: endpoint.SessionNumber,
	}
}

func openFor(decision models.AttachmentDecision, endpoint *models.EndPoint) pkgbssci.OpenPropagation {
	return pkgbssci.OpenPropagation{
		Decision: decision, EndpointID: endpoint.ID, DecidedAt: endpoint.AttachmentChangedAt,
		SetupNumber: endpoint.SetupNumber, SessionNumber: endpoint.SessionNumber,
	}
}

func everyEndpoint(*models.EndPoint) bool { return true }

func knownState(confirmed ...models.StationAttachment) stationHoldings {
	held := stationHoldings{confirmed: make(map[int64]models.StationAttachment), known: true}
	for _, c := range confirmed {
		held.confirmed[*c.EndpointID] = c
	}
	return held
}

func workOf(actions []syncAction) map[int64]models.AttachmentDecision {
	work := make(map[int64]models.AttachmentDecision)
	for _, a := range actions {
		work[a.endpoint.ID] = a.decision
	}
	return work
}

// Work is the decisions in force, less what the station confirmed, less what is already in flight.
func TestStationWorkIsDecisionsLessConfirmedLessOpen(t *testing.T) {
	attached := models.EndpointStatusAttached
	fresh := workEndpoint(1, attached)
	confirmed := workEndpoint(2, attached)
	inFlight := workEndpoint(3, attached)
	newSetup := workEndpoint(4, attached)
	newSetup.SetupNumber++
	oldPropagate := workEndpoint(5, attached)
	later := workDecidedAt.Add(time.Minute)
	staleOpen := openFor(models.DecisionAttached, oldPropagate)
	oldPropagate.AttachmentChangedAt = &later
	endpoints := []*models.EndPoint{fresh, confirmed, inFlight, newSetup, oldPropagate}
	held := knownState(confirmedAs(confirmed, models.DecisionAttached), confirmedAs(workEndpoint(4, attached), models.DecisionAttached))
	open := openPropagations{openFor(models.DecisionAttached, inFlight), staleOpen}

	work := workOf(stationWork(endpoints, everyEndpoint, held, open))

	assert.Equal(t, map[int64]models.AttachmentDecision{
		1: models.DecisionAttached,
		4: models.DecisionAttached,
		5: models.DecisionAttached,
	}, work, "a changed setup or a newer decision is sent again; confirmed and in-flight ones are not")
}

// A station holds what it confirmed: a detached decision over it is work, over nothing it is not.
func TestStationWorkDetachesOnlyWhatTheStationHolds(t *testing.T) {
	held := workEndpoint(1, models.EndpointStatusDetached)
	neverHeld := workEndpoint(2, models.EndpointStatusDetached)
	detachedAlready := workEndpoint(3, models.EndpointStatusDetached)
	inFlight := workEndpoint(4, models.EndpointStatusDetached)
	endpoints := []*models.EndPoint{held, neverHeld, detachedAlready, inFlight}
	state := knownState(
		confirmedAs(workEndpoint(1, models.EndpointStatusAttached), models.DecisionAttached),
		confirmedAs(detachedAlready, models.DecisionDetached),
		confirmedAs(workEndpoint(4, models.EndpointStatusAttached), models.DecisionAttached))
	open := openPropagations{openFor(models.DecisionDetached, inFlight)}

	work := workOf(stationWork(endpoints, everyEndpoint, state, open))

	assert.Equal(t, map[int64]models.AttachmentDecision{1: models.DecisionDetached}, work)
}

// A session without recorded state may hold any endpoint: every detached one is sent, as before.
func TestStationWorkOfASessionWithoutRecordedStateDetachesEveryDetachedEndpoint(t *testing.T) {
	endpoints := []*models.EndPoint{workEndpoint(1, models.EndpointStatusDetached), workEndpoint(2, models.EndpointStatusAttached)}

	work := workOf(stationWork(endpoints, everyEndpoint, stationHoldings{}, nil))

	assert.Equal(t, map[int64]models.AttachmentDecision{1: models.DecisionDetached, 2: models.DecisionAttached}, work)
}

// An endpoint the station is not to be given is detached when it holds it, and is no work otherwise.
func TestStationWorkDetachesAnEndpointTheStationIsNoLongerGiven(t *testing.T) {
	holding := workEndpoint(1, models.EndpointStatusAttached)
	never := workEndpoint(2, models.EndpointStatusAttached)
	notGiven := func(*models.EndPoint) bool { return false }
	state := knownState(confirmedAs(holding, models.DecisionAttached))

	work := workOf(stationWork([]*models.EndPoint{holding, never}, notGiven, state, nil))

	assert.Equal(t, map[int64]models.AttachmentDecision{1: models.DecisionDetached}, work)
}

// Which endpoints a station is sent is decided by the endpoint's rules.
func TestStationReachFollowsTheEndpointRules(t *testing.T) {
	ownerTenant, otherTenant := int64(1), int64(2)
	preAttached := func(rules models.RulesStatus) *models.EndPoint {
		return &models.EndPoint{TenantID: ownerTenant, PreAttach: true, RulesStatus: rules}
	}
	joined := &models.EndPoint{TenantID: ownerTenant, RulesStatus: models.RulesActive}
	owners := NewStationReach(models.NetworkKeyOwnerStations)
	all := NewStationReach(models.NetworkKeyAllStations)

	assert.True(t, owners.For(preAttached(models.RulesPrevious))(otherTenant), "the previous rules send every station a pre-attached endpoint")
	assert.True(t, owners.For(preAttached(models.RulesDraining))(otherTenant), "a draining endpoint still follows them")
	assert.False(t, owners.For(preAttached(models.RulesActive))(otherTenant), "a foreign station is not given a permanent key")
	assert.True(t, owners.For(preAttached(models.RulesActive))(ownerTenant))
	assert.True(t, owners.For(joined)(otherTenant), "a joined endpoint has no permanent key to protect")
	assert.True(t, all.For(preAttached(models.RulesActive))(otherTenant))
}

// The key an endpoint joins with is all that can be sent before its first join.
func TestStationReachKeepsTheJoinKeyOfAnUnjoinedEndpointInItsCompany(t *testing.T) {
	ownerTenant, otherTenant := int64(1), int64(2)
	reach := NewStationReach(models.NetworkKeyAllStations)
	unjoined := &models.EndPoint{TenantID: ownerTenant, Bidi: true, RulesStatus: models.RulesPrevious}
	joined := &models.EndPoint{TenantID: ownerTenant, Bidi: true, SessionNumber: 1, HasSession: true, RulesStatus: models.RulesPrevious}

	ended := &models.EndPoint{TenantID: ownerTenant, Bidi: true, SessionNumber: 3, RulesStatus: models.RulesPrevious}

	assert.True(t, reach.For(unjoined)(ownerTenant), "its own stations serve it as before")
	assert.False(t, reach.For(unjoined)(otherTenant), "another company's station is not given the key it joins with")
	assert.False(t, reach.For(ended)(otherTenant), "nor once a new network key ended the session it had")
	assert.True(t, reach.For(joined)(otherTenant), "a session key serves the endpoint everywhere")
}

func ptr(v int64) *int64 { return &v }
