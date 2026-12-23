package events

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/adapters/streamwake"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/grpcservices"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/authz"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	stationScopeTenant int64  = 71
	ownStation         uint64 = 0x70B3D59CD0007101
	otherStation       uint64 = 0x70B3D59CD0007201
)

// everyStation is a station view under which the caller knows every station.
func everyStation() StationSight {
	return stationtest.Directory(stationtest.Everyone{})
}

// sharedRadioEvents keeps one event of the tenant that names a station.
func sharedRadioEvents() (*Service, *mockEventStore) {
	store := newMockEventStore()
	store.add(&models.SystemEvent{ID: "1", CreatedAt: time.Now()})
	owners := stationtest.Owners{stationScopeTenant: {ownStation}}
	return New(store, &mockResolver{}, registrationAt{registered: true}, stationtest.Directory(owners),
		time.Second, testStreamOverlap, streamwake.NewSignal(), 100, &mockLogger{}), store
}

func TestEvents_AnotherTenantsStationFindsNothing(t *testing.T) {
	svc, store := sharedRadioEvents()
	ctx := testutil.TestContext()

	listed, total, err := svc.List(ctx, stationScopeTenant, &grpcservices.EventFilters{BsEUI: mioty.FormatEUI64(otherStation)}, 10, 0)
	require.NoError(t, err)
	assert.Empty(t, listed)
	assert.Zero(t, total)

	listed, total, err = svc.ListByBaseStation(ctx, stationScopeTenant, mioty.EUI64Bytes(otherStation), nil, 10, 0)
	require.NoError(t, err)
	assert.Empty(t, listed)
	assert.Zero(t, total)
	assert.Zero(t, store.listCallCount, "no event is read under another tenant's station")
}

func TestEvents_TheTenantsOwnStationAndAnAdministratorFindEvents(t *testing.T) {
	svc, _ := sharedRadioEvents()
	ctx := testutil.TestContext()

	listed, _, err := svc.ListByBaseStation(ctx, stationScopeTenant, mioty.EUI64Bytes(ownStation), nil, 10, 0)
	require.NoError(t, err)
	assert.Len(t, listed, 1)

	admin := authz.WithRoles(ctx, authz.AllRoles)
	listed, _, err = svc.List(admin, stationScopeTenant, &grpcservices.EventFilters{BsEUI: mioty.FormatEUI64(otherStation)}, 10, 0)
	require.NoError(t, err)
	assert.Len(t, listed, 1)
	listed, _, err = svc.ListByBaseStation(admin, stationScopeTenant, mioty.EUI64Bytes(otherStation), nil, 10, 0)
	require.NoError(t, err)
	assert.Len(t, listed, 1)
}
