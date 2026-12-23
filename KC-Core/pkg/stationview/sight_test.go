package stationview

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/authz"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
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

func (r *registry) OwnedStations(_ context.Context, tenantID int64, euis []uint64) ([]models.OwnedStation, error) {
	r.lookups++
	r.asked = euis
	if r.err != nil {
		return nil, r.err
	}
	var owned []models.OwnedStation
	for _, eui := range euis {
		for _, mine := range r.owned[tenantID] {
			if eui == mine {
				owned = append(owned, models.OwnedStation{EUI: euiOf(eui), ID: int64(eui & 0xFF), Name: nameOf(eui)})
			}
		}
	}
	return owned, nil
}

func euiOf(eui uint64) models.EUI {
	return models.EUI(mioty.EUI64Bytes(eui)[0:8:8])
}

func nameOf(eui uint64) string { return "station-" + mioty.FormatEUI64(eui) }

func directory(t *testing.T, r *registry) *Directory {
	t.Helper()
	return NewDirectory(r)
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
	assert.Equal(t, []uint64{otherStation, NoStation}, UplinkStations(seen)[1:])
}

func TestUplink_AnAdministratorSeesTheStoredUplink(t *testing.T) {
	stored := uplinkHeardByBoth()

	seen := Sight{everything: true}.Uplink(stored, NoStation)

	assert.Same(t, stored, seen)
}

func TestUplinks_RendersEveryMessage(t *testing.T) {
	sight := Sight{own: map[uint64]models.OwnedStation{}}

	seen := sight.Uplinks([]*mioty.ULDataMessage{uplinkHeardByBoth(), nil}, viewStandIn)

	require.Len(t, seen, 2)
	assert.Equal(t, viewStandIn, seen[0].BsEui)
	assert.Nil(t, seen[1])
}

func TestUplink_ReceptionsByForeignStationsCollapseIntoTheStrongestOne(t *testing.T) {
	r := &registry{owned: map[int64][]uint64{viewTenant: {ownStation}}}
	stored := &mioty.ULDataMessage{ID: "u2", BsEui: ownStation, BaseStations: []mioty.BaseStationReception{
		{BsEui: otherStation, RxTime: 1, Snr: 2, Rssi: -90},
		{BsEui: ownStation, RxTime: 2, Snr: 3, Rssi: -95},
		{BsEui: otherStation2, RxTime: 3, Snr: 8, Rssi: -70},
		{BsEui: otherStation, RxTime: 4, Snr: 5, Rssi: -80},
	}}
	sight, err := directory(t, r).Sight(context.Background(), Tenant(viewTenant), UplinkStations(stored)...)
	require.NoError(t, err)

	seen := sight.Uplink(stored, viewStandIn)

	require.Len(t, seen.BaseStations, 2)
	assert.Equal(t, mioty.BaseStationReception{BsEui: viewStandIn, RxTime: 3, Snr: 8, Rssi: -70}, seen.BaseStations[0])
	assert.Equal(t, ownStation, seen.BaseStations[1].BsEui)
	assert.Len(t, stored.BaseStations, 4, "the stored uplink is untouched")
}

func TestUplink_AForeignTieKeepsTheFirstReception(t *testing.T) {
	stored := &mioty.ULDataMessage{ID: "u3", BsEui: otherStation, BaseStations: []mioty.BaseStationReception{
		{BsEui: otherStation, RxTime: 1, Snr: 4, Rssi: -90},
		{BsEui: otherStation2, RxTime: 2, Snr: 4, Rssi: -60},
	}}

	seen := Sight{own: map[uint64]models.OwnedStation{}}.Uplink(stored, viewStandIn)

	require.Len(t, seen.BaseStations, 1)
	assert.Equal(t, int64(1), seen.BaseStations[0].RxTime)
}

func TestSight_OwnIsTheViewersRecordOfItsOwnStationOnly(t *testing.T) {
	r := &registry{owned: map[int64][]uint64{viewTenant: {ownStation}}}
	sight, err := directory(t, r).Sight(context.Background(), Tenant(viewTenant), ownStation, otherStation)
	require.NoError(t, err)

	own, ok := sight.Own(ownStation)
	assert.True(t, ok)
	assert.Equal(t, nameOf(ownStation), own.Name)
	assert.Equal(t, ownStation, own.EUI.ToUint64())
	_, ok = sight.Own(otherStation)
	assert.False(t, ok)
	_, ok = sight.Own(NoStation)
	assert.False(t, ok)
}

func storedDuplicate(primary uint64, opID int64, stations ...uint64) *mioty.ULDataMessage {
	duplicate := len(stations) > 1
	msg := &mioty.ULDataMessage{ID: "d1", BsEui: primary, OpId: opID, Duplicate: &duplicate}
	for i, station := range stations {
		msg.BaseStations = append(msg.BaseStations, mioty.BaseStationReception{BsEui: station, RxTime: int64(i), Snr: float64(i)})
	}
	return msg
}

func seenDuplicate(t *testing.T, owned []uint64, stored *mioty.ULDataMessage) *mioty.ULDataMessage {
	t.Helper()
	r := &registry{owned: map[int64][]uint64{viewTenant: owned}}
	sight, err := directory(t, r).Sight(context.Background(), Tenant(viewTenant), UplinkStations(stored)...)
	require.NoError(t, err)
	return sight.Uplink(stored, NoStation)
}

func TestUplink_TwoForeignReceptionsAreNotADuplicateToTheViewer(t *testing.T) {
	stored := storedDuplicate(otherStation, 41, otherStation, otherStation2)

	seen := seenDuplicate(t, nil, stored)

	require.NotNil(t, seen.Duplicate)
	assert.False(t, *seen.Duplicate)
	assert.True(t, *stored.Duplicate, "the stored uplink is untouched")
}

func TestUplink_OneOwnAndOneForeignReceptionAreADuplicate(t *testing.T) {
	stored := storedDuplicate(otherStation, 41, otherStation, ownStation)

	seen := seenDuplicate(t, []uint64{ownStation}, stored)

	assert.True(t, *seen.Duplicate)
}

func TestUplink_OneOwnAndTwoForeignReceptionsAreADuplicate(t *testing.T) {
	stored := storedDuplicate(otherStation, 41, otherStation, ownStation, otherStation2)

	seen := seenDuplicate(t, []uint64{ownStation}, stored)

	assert.True(t, *seen.Duplicate)
	assert.Len(t, seen.BaseStations, 2)
}

func TestUplink_TwoOwnReceptionsAreADuplicate(t *testing.T) {
	stored := storedDuplicate(ownStation, 41, ownStation, ownStation2)

	seen := seenDuplicate(t, []uint64{ownStation, ownStation2}, stored)

	assert.True(t, *seen.Duplicate)
}

func TestUplink_ADuplicateWithoutListedReceptionsIsNotShownAsOne(t *testing.T) {
	stored := storedDuplicate(otherStation, 41)
	duplicate := true
	stored.Duplicate = &duplicate

	seen := seenDuplicate(t, nil, stored)

	assert.False(t, *seen.Duplicate)
}

func TestUplink_TheOperationIdOfAForeignPrimaryIsNotShown(t *testing.T) {
	foreign := seenDuplicate(t, []uint64{ownStation}, storedDuplicate(otherStation, 41, otherStation, ownStation))
	own := seenDuplicate(t, []uint64{ownStation}, storedDuplicate(ownStation, 42, ownStation, otherStation))

	assert.Zero(t, foreign.OpId)
	assert.Equal(t, int64(42), own.OpId)
}

func TestUplink_ThePacketCounterReuseStaysForEveryViewer(t *testing.T) {
	stored := storedDuplicate(otherStation, 41, otherStation)
	stored.PacketCntReused = true

	seen := seenDuplicate(t, nil, stored)

	assert.True(t, seen.PacketCntReused)
}
