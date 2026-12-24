package bssciservices

import (
	pkgbssci "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// StationReach decides which base stations are given an endpoint, by the
// rules the endpoint follows.
type StationReach struct {
	byRules models.ByRules[func(*models.EndPoint) pkgbssci.StationFilter]
}

// allStations is the whole radio network: the base stations of a service
// center form one, whichever tenant they serve.
func allStations(int64) bool { return true }

// ownStations is the base stations of the endpoint's own tenant.
func ownStations(endpoint *models.EndPoint) pkgbssci.StationFilter {
	return func(stationTenantID int64) bool { return stationTenantID == endpoint.TenantID }
}

// previousReach gives an endpoint to every station, except one that is meant
// to join over the air and has not: all it can be sent with is the key it
// joins with, which other tenants' stations are never given.
func previousReach(endpoint *models.EndPoint) pkgbssci.StationFilter {
	if endpoint.PreAttach || endpoint.SessionNumber > 0 {
		return allStations
	}
	return ownStations(endpoint)
}

// NewStationReach creates the reach of endpoints; on the new rules the scope
// names who is given the permanent network key of a pre-attached endpoint.
func NewStationReach(scope models.NetworkKeyScope) StationReach {
	return StationReach{byRules: models.ByRules[func(*models.EndPoint) pkgbssci.StationFilter]{
		Previous: previousReach,
		Active: func(endpoint *models.EndPoint) pkgbssci.StationFilter {
			if !endpoint.PreAttach {
				return allStations
			}
			return func(stationTenantID int64) bool { return scope.Reaches(stationTenantID, endpoint.TenantID) }
		},
	}}
}

// For returns the filter of the stations the endpoint is given to.
func (r StationReach) For(endpoint *models.EndPoint) pkgbssci.StationFilter {
	return r.byRules.For(endpoint.RulesStatus)(endpoint)
}
