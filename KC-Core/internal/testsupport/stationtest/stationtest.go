// Package stationtest registers base stations to tenants for tests that need
// to know which stations a tenant may see.
package stationtest

import (
	"context"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// Owners lists the unnamed stations each tenant registered.
type Owners map[int64][]uint64

// OwnedStations returns which of the stations the tenant registered.
func (o Owners) OwnedStations(_ context.Context, tenantID int64, euis []uint64) ([]models.OwnedStation, error) {
	var owned []models.OwnedStation
	for _, eui := range euis {
		for _, mine := range o[tenantID] {
			if eui == mine {
				owned = append(owned, models.OwnedStation{EUI: eui64(eui)})
			}
		}
	}
	return owned, nil
}

// Named lists the stations each tenant registered, with their IDs and names.
type Named map[int64][]models.OwnedStation

var _ stationview.Ownership = Named(nil)

// OwnedStations returns which of the stations the tenant registered.
func (n Named) OwnedStations(_ context.Context, tenantID int64, euis []uint64) ([]models.OwnedStation, error) {
	var owned []models.OwnedStation
	for _, eui := range euis {
		for _, mine := range n[tenantID] {
			if eui == mine.EUI.ToUint64() {
				owned = append(owned, mine)
			}
		}
	}
	return owned, nil
}

// Everyone owns every station it is asked about, for tests where every
// station is the tenant's own.
type Everyone struct{}

// OwnedStations returns every station asked about.
func (Everyone) OwnedStations(_ context.Context, _ int64, euis []uint64) ([]models.OwnedStation, error) {
	owned := make([]models.OwnedStation, len(euis))
	for i, eui := range euis {
		owned[i] = models.OwnedStation{EUI: eui64(eui)}
	}
	return owned, nil
}

// Station is the owned station with the EUI, ID and name.
func Station(eui uint64, id int64, name string) models.OwnedStation {
	return models.OwnedStation{EUI: eui64(eui), ID: id, Name: name}
}

// Directory builds the station view over the owners.
func Directory(owners stationview.Ownership) *stationview.Directory {
	return stationview.NewDirectory(owners)
}

func eui64(eui uint64) models.EUI {
	return models.EUI(mioty.EUI64Bytes(eui))
}
