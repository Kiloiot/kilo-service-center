package postgres

import (
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	duplicateViewForeignThree = uint64(0xF0B3D59CD0000553)
	duplicateViewForeignOnly  = uint32(1)
	duplicateViewOwnAndOther  = uint32(2)
	duplicateViewOwnOnly      = uint32(3)
	duplicateViewOtherOnly    = uint32(4)
)

func duplicateViewStation(t *testing.T, f *uplinkStoreFixture, eui uint64, tenantID int64, name string) {
	t.Helper()
	var station models.EUI
	binary.BigEndian.PutUint64(station[:], eui)
	insertTestBaseStation(t, f.db, station, tenantID, name)
}

func duplicateViewHeardBy(t *testing.T, f *uplinkStoreFixture, packetCnt uint32, stations ...uint64) {
	t.Helper()
	var rxTime int64
	for i, station := range stations {
		req := uplinkRequest(uplinkStoreTenantA, uplinkStoreEpEui, station, packetCnt, []byte{byte(packetCnt)})
		if i == 0 {
			rxTime = req.Message.RxTime
		}
		withReceptionTime(req, rxTime)
		_, err := f.store.Persist(testutil.TestContext(), req)
		require.NoError(t, err)
	}
}

func duplicateViewCounters(t *testing.T, repo *MessageRepository, filter mioty.ULDataMessageFilter) []uint32 {
	t.Helper()
	listed, total, err := repo.ListULDataMessages(testutil.TestContext(), filter)
	require.NoError(t, err)
	counters := make([]uint32, 0, len(listed))
	for _, msg := range listed {
		counters = append(counters, msg.PacketCnt)
	}
	assert.Equal(t, int64(len(counters)), total)
	return counters
}

func TestMessageRepository_DuplicateFilterAnswersAsTheTenantSeesTheUplink(t *testing.T) {
	f := newUplinkStoreFixture(t)
	duplicateViewStation(t, f, uplinkStoreBsEuiOne, uplinkStoreTenantA, "own")
	duplicateViewStation(t, f, uplinkStoreBsEuiTwo, uplinkStoreTenantB, "foreign-two")
	duplicateViewStation(t, f, duplicateViewForeignThree, uplinkStoreTenantB, "foreign-three")
	duplicateViewHeardBy(t, f, duplicateViewForeignOnly, uplinkStoreBsEuiTwo, duplicateViewForeignThree)
	duplicateViewHeardBy(t, f, duplicateViewOwnAndOther, uplinkStoreBsEuiOne, uplinkStoreBsEuiTwo)
	duplicateViewHeardBy(t, f, duplicateViewOwnOnly, uplinkStoreBsEuiOne)
	duplicateViewHeardBy(t, f, duplicateViewOtherOnly, uplinkStoreBsEuiTwo)
	repo := NewMessageRepository(f.db, f.store.clock, logger.Get())
	yes, no := true, false
	tenant := uplinkStoreTenantA

	asked := func(duplicate *bool, seenBy *int64) []uint32 {
		return duplicateViewCounters(t, repo, mioty.ULDataMessageFilter{
			TenantID: uplinkStoreTenantA, Duplicate: duplicate, DuplicateSeenBy: seenBy, Limit: uplinkStoreTestLimit,
		})
	}

	assert.ElementsMatch(t, []uint32{duplicateViewOwnAndOther}, asked(&yes, &tenant), "only an uplink the tenant's own station shared with another is a duplicate to it")
	assert.ElementsMatch(t, []uint32{duplicateViewForeignOnly, duplicateViewOwnOnly, duplicateViewOtherOnly}, asked(&no, &tenant),
		"two foreign receptions are one to the tenant, so the filter cannot tell them from a single one")
	assert.ElementsMatch(t, []uint32{duplicateViewForeignOnly, duplicateViewOwnAndOther}, asked(&yes, nil), "the stored flag is for administrators")
}

func TestMessageRepository_DuplicateFilterKnowsOwnStationsWhateverTheirFirstByte(t *testing.T) {
	const (
		ownTopBitSet = uint64(0xF1B3D59CD0000561)
		ownLowBitSet = uint64(0x01B3D59CD0000562)
		highShared   = uint32(11)
		highAlone    = uint32(12)
		lowShared    = uint32(13)
		lowAlone     = uint32(14)
	)
	f := newUplinkStoreFixture(t)
	duplicateViewStation(t, f, ownTopBitSet, uplinkStoreTenantA, "own-top-bit")
	duplicateViewStation(t, f, ownLowBitSet, uplinkStoreTenantA, "own-low-bit")
	duplicateViewStation(t, f, uplinkStoreBsEuiTwo, uplinkStoreTenantB, "foreign")
	duplicateViewHeardBy(t, f, highShared, ownTopBitSet, uplinkStoreBsEuiTwo)
	duplicateViewHeardBy(t, f, highAlone, ownTopBitSet)
	duplicateViewHeardBy(t, f, lowShared, ownLowBitSet, uplinkStoreBsEuiTwo)
	duplicateViewHeardBy(t, f, lowAlone, ownLowBitSet)
	repo := NewMessageRepository(f.db, f.store.clock, logger.Get())
	yes, no := true, false
	tenant := uplinkStoreTenantA

	asked := func(duplicate *bool) []uint32 {
		return duplicateViewCounters(t, repo, mioty.ULDataMessageFilter{
			TenantID: uplinkStoreTenantA, Duplicate: duplicate, DuplicateSeenBy: &tenant, Limit: uplinkStoreTestLimit,
		})
	}

	assert.ElementsMatch(t, []uint32{highShared, lowShared}, asked(&yes), "an own station is found whatever bits its first byte carries")
	assert.ElementsMatch(t, []uint32{highAlone, lowAlone}, asked(&no))
}
