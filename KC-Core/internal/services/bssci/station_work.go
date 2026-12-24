package bssciservices

import (
	pkgbssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// syncAction is one propagate a base station session still lacks.
type syncAction struct {
	endpoint *models.EndPoint
	decision models.AttachmentDecision
}

// stationHoldings is what the service center knows a station session holds:
// the decisions the station confirmed. A session whose state is not known
// may hold any endpoint.
type stationHoldings struct {
	confirmed map[int64]models.StationAttachment
	known     bool
}

// holdsAttached reports whether the station confirmed holding the endpoint, or may hold it.
func (h stationHoldings) holdsAttached(endpointID int64) bool {
	confirmed, known := h.confirmed[endpointID]
	if !known {
		return !h.known
	}
	return confirmed.Decision == models.DecisionAttached
}

// openPropagations are the propagates in flight on the station's session.
type openPropagations []pkgbssci.OpenPropagation

func (o openPropagations) carry(decision models.AttachmentDecision, endpoint *models.EndPoint) bool {
	for _, open := range o {
		if open.Carries(decision, endpoint) {
			return true
		}
	}
	return false
}

// stationWork is what a base station session lacks among the endpoints: the
// decisions in force less the ones it confirmed less the ones in flight. An
// endpoint is attached when it is attached and the station is to be given it,
// and detached when the station holds an endpoint it is not to hold.
func stationWork(endpoints []*models.EndPoint, reaches func(*models.EndPoint) bool, held stationHoldings, open openPropagations) []syncAction {
	var work []syncAction
	for _, endpoint := range endpoints {
		decision, needed := decisionLacked(endpoint, reaches(endpoint), held)
		if needed && !open.carry(decision, endpoint) {
			work = append(work, syncAction{endpoint: endpoint, decision: decision})
		}
	}
	return work
}

// decisionLacked is the propagate the station lacks for the endpoint, if any.
func decisionLacked(endpoint *models.EndPoint, given bool, held stationHoldings) (models.AttachmentDecision, bool) {
	if endpoint.EpStatus == models.EndpointStatusAttached && given {
		confirmed, known := held.confirmed[endpoint.ID]
		return models.DecisionAttached, !known || !confirmed.Holds(endpoint)
	}
	return models.DecisionDetached, held.holdsAttached(endpoint.ID)
}
