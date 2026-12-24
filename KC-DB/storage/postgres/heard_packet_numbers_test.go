package postgres

import (
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/testsupport"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	heardNumber = uint32(17)
	// heardEpEui is registered through the repository, so its record can be edited.
	heardEpEui = uint64(0x70B3D56770120017)
)

func (f *uplinkStoreFixture) endpointID(t *testing.T, epEui uint64) int64 {
	t.Helper()
	return f.count(t, `SELECT id FROM endpoints WHERE ep_eui = $1`, mioty.EUI64Bytes(epEui))
}

// hear stores a reception of heardNumber by the given station.
func (f *uplinkStoreFixture) hear(t *testing.T, epEui, bsEui uint64, rxTime int64) {
	t.Helper()
	request := uplinkRequest(uplinkStoreTenantA, epEui, bsEui, heardNumber, []byte{0x17}, models.DeliveryChannelSCACI)
	withReceptionTime(request, rxTime)
	_, err := f.store.Persist(testutil.TestContext(), request)
	require.NoError(t, err)
}

func TestHeardPacketNumbers_NameTheFirstReceptionAndARepeat(t *testing.T) {
	f := newUplinkStoreFixture(t)
	ctx := testutil.TestContext()
	numbers := NewHeardPacketNumbers(f.db)
	endpointID := f.endpointID(t, uplinkStoreEpEui)
	rxTime := f.clock.Now().UnixNano()

	_, err := numbers.FirstHeard(ctx, uplinkStoreTenantA, endpointID, heardNumber)
	require.ErrorIs(t, err, storage.ErrNotFound)

	f.hear(t, uplinkStoreEpEui, uplinkStoreBsEuiOne, rxTime)
	f.hear(t, uplinkStoreEpEui, uplinkStoreBsEuiTwo, rxTime+uplinkStoreRadioSkew.Nanoseconds())
	first, err := numbers.FirstHeard(ctx, uplinkStoreTenantA, endpointID, heardNumber)
	require.NoError(t, err)
	assert.Equal(t, models.HeardPacketNumber{RxTime: rxTime}, *first, "another station's reception is no repeat")

	late := rxTime + uplinkStoreLateArrival.Nanoseconds()
	f.hear(t, uplinkStoreEpEui, uplinkStoreBsEuiTwo, late)
	repeated, err := numbers.FirstHeard(ctx, uplinkStoreTenantA, endpointID, heardNumber)
	require.NoError(t, err)
	assert.Equal(t, models.HeardPacketNumber{RxTime: late, Repeat: true}, *repeated)

	_, err = numbers.FirstHeard(ctx, uplinkStoreTenantB, endpointID, heardNumber)
	assert.ErrorIs(t, err, storage.ErrNotFound, "another company learns nothing")
}

func TestHeardPacketNumbers_StartAnewWithAJoinOrANewKey(t *testing.T) {
	update := func(edit func(*models.EndPoint)) func(*testing.T, *uplinkStoreFixture) {
		return func(t *testing.T, f *uplinkStoreFixture) {
			t.Helper()
			ctx := testutil.TestContext()
			endpoints := NewEndPointRepository(f.db, testsupport.TestCipher(), clock.SystemClock{}, logger.Get())
			stored, err := endpoints.GetByID(ctx, f.endpointID(t, heardEpEui), uplinkStoreTenantA)
			require.NoError(t, err)
			edit(stored)
			require.NoError(t, endpoints.Update(ctx, stored))
		}
	}
	for _, c := range []struct {
		name   string
		change func(*testing.T, *uplinkStoreFixture)
		anew   bool
	}{
		{"a join", func(t *testing.T, f *uplinkStoreFixture) { f.attachOverTheAir(t, uplinkStoreTenantA, heardEpEui) }, true},
		{"a new network key", update(func(e *models.EndPoint) { e.NwkSnKey, e.NwkSnKeyEdit = activationOtherKey, models.KeyReplaced }), true},
		{"a new application key", update(func(e *models.EndPoint) { e.AppKey, e.AppKeyEdit = activationOtherKey, models.KeyReplaced }), true},
		{"a new name", update(func(e *models.EndPoint) { e.Name = "renamed" }), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newUplinkStoreFixture(t)
			endpoint := &models.EndPoint{Name: "heard", TenantID: uplinkStoreTenantA, OwnerTenantID: uplinkStoreTenantA,
				NwkSnKey: activationTestKey, EPClass: mioty.EndpointClassBidirectional}
			binary.BigEndian.PutUint64(endpoint.EUI[:], heardEpEui)
			require.NoError(t, NewEndPointRepository(f.db, testsupport.TestCipher(), clock.SystemClock{}, logger.Get()).Create(testutil.TestContext(), endpoint))
			f.hear(t, heardEpEui, uplinkStoreBsEuiOne, f.clock.Now().UnixNano())

			c.change(t, f)

			_, err := NewHeardPacketNumbers(f.db).FirstHeard(testutil.TestContext(), uplinkStoreTenantA, f.endpointID(t, heardEpEui), heardNumber)
			if c.anew {
				require.ErrorIs(t, err, storage.ErrNotFound)
				return
			}
			require.NoError(t, err)
		})
	}
}
