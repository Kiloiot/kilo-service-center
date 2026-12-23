package bssci

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
)

const (
	identityTenant      = int64(5)
	identityOtherTenant = int64(6)
	identityStation     = uint64(0x70B3D59CD0000A01)
	identityStationID   = int64(11)
	identityStationName = "roof"
)

type failingSight struct{}

func (failingSight) Sight(context.Context, stationview.Viewer, ...uint64) (stationview.Sight, error) {
	return stationview.Sight{}, errors.New("registry down")
}

func identityDirectory() StationSight {
	return stationtest.Directory(stationtest.Named{
		identityTenant: {stationtest.Station(identityStation, identityStationID, identityStationName)},
	})
}

func TestIdentifyStation_NamesTheTenantsOwnStation(t *testing.T) {
	station := IdentifyStation(context.Background(), identityDirectory(), identityTenant, identityStation)

	require.False(t, station.Foreign())
	assert.Equal(t, "70B3D59CD0000A01", station.EUI)
	assert.Equal(t, identityStationName, station.Name)
	require.NotNil(t, station.ID)
	assert.Equal(t, identityStationID, *station.ID)
}

func TestIdentifyStation_AnotherTenantsStationStaysForeign(t *testing.T) {
	station := IdentifyStation(context.Background(), identityDirectory(), identityOtherTenant, identityStation)

	assert.True(t, station.Foreign())
	assert.Nil(t, station.ID)
	assert.Empty(t, station.Name)
}

func TestIdentifyStation_AFailedLookupStaysForeign(t *testing.T) {
	station := IdentifyStation(context.Background(), failingSight{}, identityTenant, identityStation)

	assert.True(t, station.Foreign())
}

func TestIdentifyStation_NoStationIsForeign(t *testing.T) {
	assert.True(t, IdentifyStation(context.Background(), identityDirectory(), identityTenant, stationview.NoStation).Foreign())
}
