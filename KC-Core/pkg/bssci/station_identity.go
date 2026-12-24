package bssci

import (
	"context"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// StationSight resolves which base stations a viewer may know.
type StationSight interface {
	Sight(ctx context.Context, viewer stationview.Viewer, euis ...uint64) (stationview.Sight, error)
}

// StationIdentity is how an event names a base station: by its EUI, name and
// ID when it is registered to the tenant the event is filed under, and only
// as a station of another tenant otherwise, so an endpoint's owner never
// learns which of another tenant's stations served it.
type StationIdentity struct {
	EUI  string
	Name string
	ID   *int64
}

// IdentifyStation names the base station bsEUI for an event of tenantID; a
// station the tenant may not know, or one that cannot be looked up, is named
// as another tenant's.
func IdentifyStation(ctx context.Context, stations StationSight, tenantID int64, bsEUI uint64) StationIdentity {
	sight, err := stations.Sight(ctx, stationview.Tenant(tenantID), bsEUI)
	if err != nil {
		return StationIdentity{}
	}
	own, ok := sight.Own(bsEUI)
	if !ok {
		return StationIdentity{}
	}
	return StationIdentity{EUI: mioty.FormatEUI64(bsEUI), Name: own.Name, ID: &own.ID}
}

// Foreign reports whether the station is another tenant's.
func (s StationIdentity) Foreign() bool { return s.EUI == "" }

// Label renders the station as "name (EUI)", its EUI when it has no name, or
// as another tenant's station.
func (s StationIdentity) Label() string {
	switch {
	case s.Foreign():
		return ForeignStationLabel
	case s.Name == "":
		return s.EUI
	default:
		return fmt.Sprintf(stationLabelFmt, s.Name, s.EUI)
	}
}

// AddDetails writes the station's EUI and name into event details; another
// tenant's station adds nothing.
func (s StationIdentity) AddDetails(details map[string]interface{}) {
	if s.Foreign() {
		return
	}
	details[models.EventDetailKeyBsEui] = s.EUI
	if s.Name != "" {
		details[models.EventDetailKeyBaseStationName] = s.Name
	}
}

// viaStationTitle titles an endpoint event with the station that heard it,
// or with foreignFormat when that station is another tenant's.
func viaStationTitle(ownFormat, foreignFormat string, epEUI uint64, station StationIdentity) string {
	if station.Foreign() {
		return fmt.Sprintf(foreignFormat, mioty.FormatEUI64(epEUI))
	}
	return fmt.Sprintf(ownFormat, mioty.FormatEUI64(epEUI), station.EUI)
}
