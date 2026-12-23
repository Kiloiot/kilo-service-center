// Package stationview decides which base stations a tenant may know about.
// Every tenant's stations form one radio network, so a station of one tenant
// receives the uplinks of another tenant's endpoints; the endpoint's owner
// still gets its messages, but never learns which station of another tenant
// heard them, nor how many such stations there are. A system administrator
// sees every station.
package stationview

import (
	"context"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/authz"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// ForeignSignalVisible decides whether a tenant sees the radio values of a
// reception by another tenant's base station; the station stays unnamed
// either way.
const ForeignSignalVisible = true

// NoStation is the stand-in that leaves another tenant's station unnamed.
const NoStation uint64 = 0

// StandInStation names another tenant's station where a protocol requires a
// station EUI; its group bit marks it as no single station's, and no station
// can be registered under it.
const StandInStation uint64 = 0xFFFFFFFFFFFFFFFF

// Viewer is who is shown base stations: a tenant, or a system administrator
// acting in it.
type Viewer struct {
	TenantID int64
	Admin    bool
}

// Caller is the viewer of a request served in tenantID.
func Caller(ctx context.Context, tenantID int64) Viewer {
	return Viewer{TenantID: tenantID, Admin: authz.FromContext(ctx).Admin}
}

// Tenant is the viewer of what is sent to tenantID's own channels, which no
// administrator reads.
func Tenant(tenantID int64) Viewer {
	return Viewer{TenantID: tenantID}
}

// Ownership finds which of the stations a tenant registered.
type Ownership interface {
	OwnedStations(ctx context.Context, tenantID int64, euis []uint64) ([]uint64, error)
}

// Directory answers which base stations a viewer may know.
type Directory struct {
	owners Ownership
}

// NewDirectory builds the directory over the registered stations.
func NewDirectory(owners Ownership) *Directory {
	return &Directory{owners: owners}
}

// Sight resolves the stations for the viewer in one lookup; an
// administrator needs none.
func (d *Directory) Sight(ctx context.Context, viewer Viewer, euis ...uint64) (Sight, error) {
	if viewer.Admin {
		return Sight{everything: true, foreignSignal: ForeignSignalVisible}, nil
	}
	sight := Sight{own: map[uint64]struct{}{}, foreignSignal: ForeignSignalVisible}
	asked := distinctStations(euis)
	if len(asked) == 0 {
		return sight, nil
	}
	owned, err := d.owners.OwnedStations(ctx, viewer.TenantID, asked)
	if err != nil {
		return Sight{}, fmt.Errorf("station view: %w", err)
	}
	for _, eui := range owned {
		sight.own[eui] = struct{}{}
	}
	return sight, nil
}

func distinctStations(euis []uint64) []uint64 {
	seen := make(map[uint64]struct{}, len(euis))
	distinct := make([]uint64, 0, len(euis))
	for _, eui := range euis {
		if _, dup := seen[eui]; dup || eui == NoStation {
			continue
		}
		seen[eui] = struct{}{}
		distinct = append(distinct, eui)
	}
	return distinct
}

// UplinkStations lists every station the uplinks name: their primary
// receivers and every reception.
func UplinkStations(msgs ...*mioty.ULDataMessage) []uint64 {
	var euis []uint64
	for _, msg := range msgs {
		if msg == nil {
			continue
		}
		euis = append(euis, msg.BsEui)
		for _, reception := range msg.BaseStations {
			euis = append(euis, reception.BsEui)
		}
	}
	return euis
}
