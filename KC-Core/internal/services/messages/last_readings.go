package messages

import (
	"context"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// LatestUplinkStore reads the uplink received last of each endpoint a
// filter keeps.
type LatestUplinkStore interface {
	LatestUplinkPerEndpoint(ctx context.Context, tenantID int64, ownOnly bool, epEuis []uint64) (map[uint64]*mioty.ULDataMessage, error)
}

// LastReadings tells, of each endpoint, the newest reading the viewer's own
// stations heard.
type LastReadings struct {
	store    LatestUplinkStore
	stations StationSight
}

// NewLastReadings builds the lookup over the store.
func NewLastReadings(store LatestUplinkStore, stations StationSight) *LastReadings {
	return &LastReadings{store: store, stations: stations}
}

// LatestReadings is, per endpoint, its newest uplink since the tenant registered
// it (an endpoint it has not registered is absent) that a station the caller may know heard, as the caller sees it: the caller's own reception and its
// arrival time (ReceivedAt). An endpoint no such station heard is absent;
// the signal of an older reading is never paired with a newer date.
func (l *LastReadings) LatestReadings(ctx context.Context, tenantID int64, epEuis []uint64) (map[uint64]*mioty.ULDataMessage, error) {
	viewer := stationview.Caller(ctx, tenantID)
	latest, err := l.store.LatestUplinkPerEndpoint(ctx, tenantID, !viewer.Admin, epEuis)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrListMessages, err)
	}
	stations := make([]*mioty.ULDataMessage, 0, len(latest))
	for _, msg := range latest {
		stations = append(stations, msg)
	}
	sight, err := l.stations.Sight(ctx, viewer, stationview.UplinkStations(stations...)...)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStationView, err)
	}
	for eui, msg := range latest {
		seen := sight.Uplink(msg, stationview.NoStation)
		if seen.ReceptionHidden {
			delete(latest, eui)
			continue
		}
		latest[eui] = seen
	}
	return latest, nil
}
