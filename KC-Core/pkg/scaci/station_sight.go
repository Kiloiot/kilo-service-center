package scaci

import (
	"context"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
)

// StationSight resolves which base stations a viewer may know.
type StationSight interface {
	Sight(ctx context.Context, viewer stationview.Viewer, euis ...uint64) (stationview.Sight, error)
}
