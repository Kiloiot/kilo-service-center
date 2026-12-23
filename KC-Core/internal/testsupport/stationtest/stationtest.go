// Package stationtest registers base stations to tenants for tests that need
// to know which stations a tenant may see.
package stationtest

import (
	"context"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
)

// Owners lists the stations each tenant registered.
type Owners map[int64][]uint64

// OwnedStations returns which of the stations the tenant registered.
func (o Owners) OwnedStations(_ context.Context, tenantID int64, euis []uint64) ([]uint64, error) {
	var owned []uint64
	for _, eui := range euis {
		for _, mine := range o[tenantID] {
			if eui == mine {
				owned = append(owned, eui)
			}
		}
	}
	return owned, nil
}

// Everyone owns every station it is asked about, for tests where every
// station is the tenant's own.
type Everyone struct{}

// OwnedStations returns every station asked about.
func (Everyone) OwnedStations(_ context.Context, _ int64, euis []uint64) ([]uint64, error) {
	return euis, nil
}

// Directory builds the station view over the owners.
func Directory(owners stationview.Ownership) *stationview.Directory {
	return stationview.NewDirectory(owners)
}
