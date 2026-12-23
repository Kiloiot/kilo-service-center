package bssciservices

import (
	"context"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
)

// StationSight resolves which base stations a tenant may know.
type StationSight interface {
	Sight(ctx context.Context, viewer stationview.Viewer, euis ...uint64) (stationview.Sight, error)
}
