package stationview

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/authz"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

const (
	viewTenant    = int64(7)
	ownStation    = uint64(0x70B3D59CD0000001)
	ownStation2   = uint64(0x70B3D59CD0000002)
	otherStation  = uint64(0x70B3D59CD00000B1)
	otherStation2 = uint64(0x70B3D59CD00000B2)
	viewStandIn   = uint64(0xFFFFFFFFFFFFFFFE)
)

// registry owns stations per tenant and counts the lookups it answers.
type registry struct {
	owned   map[int64][]uint64
	lookups int
	asked   []uint64
	err     error
}

func (r *registry) OwnedStations(_ context.Context, tenantID int64, euis []uint64) ([]uint64, error) {
	r.lookups++
	r.asked = euis
	if r.err != nil {
		return nil, r.err
	}
	var owned []uint64
	for _, eui := range euis {
		for _, mine := range r.owned[tenantID] {
			if eui == mine {
				owned = append(owned, eui)
			}
		}
	}
	return owned, nil
}

func directory(t *testing.T, r *registry) *Directory {
	t.Helper()
	d, err := NewDirectory(r)
	require.NoError(t, err)
	return d
}

func uplinkHeardByBoth() *mioty.ULDataMessage {
	eqSnr := 2.5
	return &mioty.ULDataMessage{
		ID: "u1", BsEui: otherStation, RxTime: 100, SNR: 9, RSSI: -70, EqSnr: &eqSnr,
		BaseStations: []mioty.BaseStationReception{
			{BsEui: otherStation, RxTime: 100, Snr: 9, Rssi: -70, EqSnr: &eqSnr},
			{BsEui: ownStation, RxTime: 101, Snr: 3, Rssi: -95},
			{BsEui: ownStation2, RxTime: 102, Snr: 4, Rssi: -99},
		},
	}
}

func TestNewDirectory_RefusesNoOwnership(t *testing.T) {
	_, err := NewDirectory(nil)
	assert.Error(t, err)
}

func TestSight_OneLookupForEveryStationAsked(t *testing.T) {
	r := &registry{owned: map[int64][]uint64{viewTenant: {ownStation}}}

	sight, err := directory(t, r).Sight(context.Background(), Tenant(viewTenant), ownStation, otherStation, ownStation, NoStation)

	require.NoError(t, err)
	assert.Equal(t, 1, r.lookups)
	assert.ElementsMatch(t, []uint64{ownStation, otherStation}, r.asked)
	assert.True(t, sight.Shows(ownStation))
	assert.False(t, sight.Shows(otherStation))
	assert.False(t, sight.Shows(NoStation))
}

func TestSight_AnAdministratorSeesEveryStationWithoutALookup(t *testing.T) {
	r := &registry{}
	ctx := authz.WithRoles(context.Background(), authz.AllRoles)

	sight, err := directory(t, r).Sight(ctx, Caller(ctx, viewTenant), otherStation)

	require.NoError(t, err)
	assert.Zero(t, r.lookups)
	assert.True(t, sight.Shows(otherStation))
	assert.Equal(t, otherStation, sight.Station(otherStation, viewStandIn))
}

func TestSight_ARequestWithoutTheAdministratorRoleIsTheTenant(t *testing.T) {
	ctx := authz.WithRoles(context.Background(), authz.Roles{TenantManager: true, BaseStationManager: true})
	assert.Equal(t, Tenant(viewTenant), Caller(ctx, viewTenant))
}

func TestSight_NothingAskedNeedsNoLookup(t *testing.T) {
	r := &registry{}

	sight, err := directory(t, r).Sight(context.Background(), Tenant(viewTenant))

	require.NoError(t, err)
	assert.Zero(t, r.lookups)
	assert.False(t, sight.Shows(ownStation))
}

func TestSight_AFailedLookupIsAnError(t *testing.T) {
	r := &registry{err: errors.New("down")}

	_, err := directory(t, r).Sight(context.Background(), Tenant(viewTenant), ownStation)

	assert.Error(t, err)
}

func TestSight_StationAndCount(t *testing.T) {
	r := &registry{owned: map[int64][]uint64{viewTenant: {ownStation, ownStation2}}}
	sight, err := directory(t, r).Sight(context.Background(), Tenant(viewTenant), ownStation, ownStation2, otherStation, otherStation2)
	require.NoError(t, err)

	assert.Equal(t, ownStation, sight.Station(ownStation, viewStandIn))
	assert.Equal(t, viewStandIn, sight.Station(otherStation, viewStandIn))
	assert.Equal(t, NoStation, sight.Station(otherStation, NoStation))
	assert.Equal(t, NoStation, sight.Station(NoStation, viewStandIn))
	assert.Equal(t, int64(2), sight.Count([]uint64{ownStation, otherStation, ownStation2, ownStation, otherStation2}))
}

func TestUplink_AForeignPrimaryGivesWayToTheStrongestOwnReception(t *testing.T) {
	r := &registry{owned: map[int64][]uint64{viewTenant: {ownStation, ownStation2}}}
	stored := uplinkHeardByBoth()
	sight, err := directory(t, r).Sight(context.Background(), Tenant(viewTenant), UplinkStations(stored)...)
	require.NoError(t, err)

	seen := sight.Uplink(stored, NoStation)

	assert.Equal(t, ownStation2, seen.BsEui)
	assert.Equal(t, 4.0, seen.SNR)
	assert.Equal(t, -99.0, seen.RSSI)
	assert.Nil(t, seen.EqSnr)
	assert.Equal(t, int64(102), seen.RxTime)
	require.Len(t, seen.BaseStations, 3)
	assert.Equal(t, NoStation, seen.BaseStations[0].BsEui)
	assert.Equal(t, 9.0, seen.BaseStations[0].Snr, "the signal of a foreign reception stays")
	assert.Equal(t, ownStation, seen.BaseStations[1].BsEui)
	assert.Equal(t, otherStation, stored.BsEui, "the stored uplink is untouched")
	assert.Equal(t, otherStation, stored.BaseStations[0].BsEui)
}

func TestUplink_WithoutAnOwnReceptionTheSignalStaysUnderTheStandIn(t *testing.T) {
	r := &registry{}
	stored := uplinkHeardByBoth()
	stored.BaseStations = stored.BaseStations[:1]
	sight, err := directory(t, r).Sight(context.Background(), Tenant(viewTenant), UplinkStations(stored)...)
	require.NoError(t, err)

	seen := sight.Uplink(stored, viewStandIn)

	assert.Equal(t, viewStandIn, seen.BsEui)
	assert.Equal(t, 9.0, seen.SNR)
	assert.Equal(t, -70.0, seen.RSSI)
	assert.Equal(t, []mioty.BaseStationReception{{BsEui: viewStandIn, RxTime: 100, Snr: 9, Rssi: -70, EqSnr: stored.EqSnr}}, seen.BaseStations)
}

func TestUplink_AnOwnPrimaryStaysAndOnlyForeignReceptionsAreUnnamed(t *testing.T) {
	r := &registry{owned: map[int64][]uint64{viewTenant: {otherStation}}}
	stored := uplinkHeardByBoth()
	sight, err := directory(t, r).Sight(context.Background(), Tenant(viewTenant), UplinkStations(stored)...)
	require.NoError(t, err)

	seen := sight.Uplink(stored, NoStation)

	assert.Equal(t, otherStation, seen.BsEui)
	assert.Equal(t, 9.0, seen.SNR)
	assert.Equal(t, []uint64{otherStation, NoStation, NoStation}, UplinkStations(seen)[1:])
}

func TestUplink_AnAdministratorSeesTheStoredUplink(t *testing.T) {
	stored := uplinkHeardByBoth()

	seen := Sight{everything: true, foreignSignal: true}.Uplink(stored, NoStation)

	assert.Same(t, stored, seen)
}

func TestUplink_WhenForeignSignalIsHiddenForeignReceptionsCarryNoRadioValues(t *testing.T) {
	dlRx := -3.0
	stored := uplinkHeardByBoth()
	stored.BaseStations[0].DlRxSnr = &dlRx
	stored.BaseStations = append(stored.BaseStations[:1], mioty.BaseStationReception{BsEui: otherStation2, Snr: 1, Rssi: -110})
	sight := Sight{own: map[uint64]struct{}{}}

	seen := sight.Uplink(stored, NoStation)

	assert.Equal(t, NoStation, seen.BsEui)
	assert.Zero(t, seen.SNR)
	assert.Zero(t, seen.RSSI)
	assert.Nil(t, seen.EqSnr)
	for _, reception := range seen.BaseStations {
		assert.Equal(t, mioty.BaseStationReception{RxTime: reception.RxTime}, reception)
	}
}

func TestUplinks_RendersEveryMessage(t *testing.T) {
	sight := Sight{own: map[uint64]struct{}{}, foreignSignal: true}

	seen := sight.Uplinks([]*mioty.ULDataMessage{uplinkHeardByBoth(), nil}, viewStandIn)

	require.Len(t, seen, 2)
	assert.Equal(t, viewStandIn, seen[0].BsEui)
	assert.Nil(t, seen[1])
}
