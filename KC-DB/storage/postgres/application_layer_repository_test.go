package postgres

import (
	"bytes"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/testsupport"
	"github.com/Kiloiot/kilo-service-center/pkg/keycrypto"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	applicationLayerTenant      = int64(910)
	applicationLayerOtherTenant = int64(911)
	// counterBeforeTheLast is one below the largest 32-bit counter.
	counterBeforeTheLast = 0xFFFFFFFE
	firstCounter         = 1
)

func setupApplicationLayerEndpoint(t *testing.T) (*sqlx.DB, int64) {
	t.Helper()
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db := SetupTestDB(t)
	createTestTenant(t, db, applicationLayerTenant, "ApplicationLayer")
	createTestTenant(t, db, applicationLayerOtherTenant, "ApplicationLayerOther")
	endpointID := insertEndpoint(t, db, EndpointInsertParams{
		EpEUI: 0x70B3D56770AA0001, Name: "ApplicationLayer-EP", TenantID: applicationLayerTenant,
	})
	return db, endpointID
}

func checkValue(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func TestApplicationSessionKeyRepository_KeepsTheLatestSessionSealed(t *testing.T) {
	db, endpointID := setupApplicationLayerEndpoint(t)
	repo := NewApplicationSessionKeyRepository(db, testsupport.TestCipher())
	ctx := testutil.TestContext()

	_, err := repo.Get(ctx, applicationLayerTenant, endpointID)
	require.ErrorIs(t, err, storage.ErrNotFound)

	save := func(check byte, attachCnt uint32, key byte) {
		t.Helper()
		require.NoError(t, repo.Save(ctx, &models.ApplicationSessionKey{
			EndpointID: endpointID, TenantID: applicationLayerTenant,
			AppKeyCheck: checkValue(check), AttachCnt: attachCnt, SessionKey: bytes.Repeat([]byte{key}, 16),
		}))
	}
	assertStored := func(check byte, attachCnt uint32, key byte) {
		t.Helper()
		got, err := repo.Get(ctx, applicationLayerTenant, endpointID)
		require.NoError(t, err)
		assert.Equal(t, checkValue(check), got.AppKeyCheck)
		assert.Equal(t, attachCnt, got.AttachCnt)
		assert.Equal(t, bytes.Repeat([]byte{key}, 16), got.SessionKey)
	}

	save(0x01, 0xFFFFFFF0, 0xA1)
	assertStored(0x01, 0xFFFFFFF0, 0xA1)

	var sealed []byte
	require.NoError(t, db.QueryRow(`SELECT session_key FROM application_session_keys WHERE endpoint_id = $1`,
		endpointID).Scan(&sealed))
	assert.True(t, keycrypto.IsEnvelope(sealed), "the session key is stored as an envelope")
	assert.NotContains(t, string(sealed), string(bytes.Repeat([]byte{0xA1}, 16)))

	save(0x01, 0xFFFFFFEF, 0xB2)
	assertStored(0x01, 0xFFFFFFF0, 0xA1)
	save(0x01, 0xFFFFFFF0, 0xB2)
	assertStored(0x01, 0xFFFFFFF0, 0xA1)
	save(0x01, 0xFFFFFFFF, 0xC3)
	assertStored(0x01, 0xFFFFFFFF, 0xC3)
	save(0x02, 3, 0xD4)
	assertStored(0x02, 3, 0xD4)

	_, err = repo.Get(ctx, applicationLayerOtherTenant, endpointID)
	assert.ErrorIs(t, err, storage.ErrNotFound, "another tenant does not read the key")
}

func TestApplicationSessionKeyRepository_RefusesAMalformedCheckValue(t *testing.T) {
	db, endpointID := setupApplicationLayerEndpoint(t)
	repo := NewApplicationSessionKeyRepository(db, testsupport.TestCipher())

	err := repo.Save(testutil.TestContext(), &models.ApplicationSessionKey{
		EndpointID: endpointID, TenantID: applicationLayerTenant,
		AppKeyCheck: []byte{0x01}, AttachCnt: 1, SessionKey: make([]byte, 16),
	})
	assert.Error(t, err)
}

func TestApplicationPacketCounterRepository_AdvancesOnlyForward(t *testing.T) {
	db, endpointID := setupApplicationLayerEndpoint(t)
	repo := NewApplicationPacketCounterRepository(db)
	ctx := testutil.TestContext()

	_, err := repo.Get(ctx, applicationLayerTenant, endpointID, models.PacketCounterApplication)
	require.ErrorIs(t, err, storage.ErrNotFound)

	advance := func(check byte, appPacketCnt, packetCnt uint32, rxTime int64) bool {
		t.Helper()
		advanced, err := repo.Advance(ctx, &models.ApplicationPacketCounter{
			EndpointID: endpointID, TenantID: applicationLayerTenant, Kind: models.PacketCounterApplication,
			KeyCheck: checkValue(check), Counter: appPacketCnt, PacketCnt: packetCnt, RxTime: rxTime,
		})
		require.NoError(t, err)
		return advanced
	}

	assert.True(t, advance(0x01, 0xFFFFFFFE, 0xFFFFFFFF, 1_000))
	assert.False(t, advance(0x01, 0xFFFFFFFE, 0xFFFFFFFF, 2_000), "the same counter does not advance")
	assert.False(t, advance(0x01, 7, 8, 3_000), "a lower counter does not advance")

	got, err := repo.Get(ctx, applicationLayerTenant, endpointID, models.PacketCounterApplication)
	require.NoError(t, err)
	assert.Equal(t, models.ApplicationPacketCounter{
		EndpointID: endpointID, TenantID: applicationLayerTenant, Kind: models.PacketCounterApplication, KeyCheck: checkValue(0x01),
		Counter: counterBeforeTheLast, PacketCnt: 0xFFFFFFFF, RxTime: 1_000,
	}, *got)

	assert.True(t, advance(0x01, 0xFFFFFFFF, 5, 4_000))
	assert.True(t, advance(0x02, 1, 6, 5_000), "a re-provisioned application key starts a new count")

	got, err = repo.Get(ctx, applicationLayerTenant, endpointID, models.PacketCounterApplication)
	require.NoError(t, err)
	assert.Equal(t, checkValue(0x02), got.KeyCheck)
	assert.Equal(t, uint32(1), got.Counter)

	_, err = repo.Get(ctx, applicationLayerOtherTenant, endpointID, models.PacketCounterApplication)
	assert.ErrorIs(t, err, storage.ErrNotFound, "another tenant does not read the counter")
}

func TestApplicationPacketCounterRepository_KeepsEachKindApart(t *testing.T) {
	db, endpointID := setupApplicationLayerEndpoint(t)
	repo := NewApplicationPacketCounterRepository(db)
	ctx := testutil.TestContext()
	advance := func(kind models.PacketCounterKind, counter uint32) bool {
		t.Helper()
		advanced, err := repo.Advance(ctx, &models.ApplicationPacketCounter{
			EndpointID: endpointID, TenantID: applicationLayerTenant, Kind: kind, KeyCheck: checkValue(0x01), Counter: counter,
		})
		require.NoError(t, err)
		return advanced
	}

	assert.True(t, advance(models.PacketCounterNetwork, 50))
	assert.True(t, advance(models.PacketCounterApplication, 3), "the application count is not the network count")
	assert.False(t, advance(models.PacketCounterNetwork, 50))
	assert.True(t, advance(models.PacketCounterNetwork, 51))

	network, err := repo.Get(ctx, applicationLayerTenant, endpointID, models.PacketCounterNetwork)
	require.NoError(t, err)
	assert.Equal(t, uint32(51), network.Counter)
	application, err := repo.Get(ctx, applicationLayerTenant, endpointID, models.PacketCounterApplication)
	require.NoError(t, err)
	assert.Equal(t, uint32(3), application.Counter)
}

func TestApplicationLayerState_GoesWithTheEndpoint(t *testing.T) {
	db, endpointID := setupApplicationLayerEndpoint(t)
	ctx := testutil.TestContext()
	require.NoError(t, NewApplicationSessionKeyRepository(db, testsupport.TestCipher()).Save(ctx,
		&models.ApplicationSessionKey{EndpointID: endpointID, TenantID: applicationLayerTenant,
			AppKeyCheck: checkValue(0x01), AttachCnt: 1, SessionKey: make([]byte, 16)}))
	_, err := NewApplicationPacketCounterRepository(db).Advance(ctx, &models.ApplicationPacketCounter{
		EndpointID: endpointID, TenantID: applicationLayerTenant, Kind: models.PacketCounterNetwork,
		KeyCheck: checkValue(0x01), Counter: firstCounter,
	})
	require.NoError(t, err)

	_, err = db.Exec(`DELETE FROM endpoints WHERE id = $1`, endpointID)
	require.NoError(t, err)

	for _, table := range []string{"application_session_keys", "application_packet_counters"} {
		var rows int
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM `+table).Scan(&rows))
		assert.Zero(t, rows, table)
	}
}

func TestApplicationLayerState_AnotherTenantDoesNotOverwriteIt(t *testing.T) {
	db, endpointID := setupApplicationLayerEndpoint(t)
	keys := NewApplicationSessionKeyRepository(db, testsupport.TestCipher())
	counters := NewApplicationPacketCounterRepository(db)
	ctx := testutil.TestContext()
	session := func(tenantID int64, check byte, attachCnt uint32, key byte) *models.ApplicationSessionKey {
		return &models.ApplicationSessionKey{EndpointID: endpointID, TenantID: tenantID,
			AppKeyCheck: checkValue(check), AttachCnt: attachCnt, SessionKey: bytes.Repeat([]byte{key}, 16)}
	}
	counter := func(tenantID int64, check byte, value uint32) *models.ApplicationPacketCounter {
		return &models.ApplicationPacketCounter{EndpointID: endpointID, TenantID: tenantID, Kind: models.PacketCounterNetwork,
			KeyCheck: checkValue(check), Counter: value, PacketCnt: value, RxTime: int64(value)}
	}
	require.NoError(t, keys.Save(ctx, session(applicationLayerTenant, 0x01, 5, 0xA1)))
	advanced, err := counters.Advance(ctx, counter(applicationLayerTenant, 0x01, 10))
	require.NoError(t, err)
	require.True(t, advanced)

	require.NoError(t, keys.Save(ctx, session(applicationLayerOtherTenant, 0x02, 9, 0xB2)))
	advanced, err = counters.Advance(ctx, counter(applicationLayerOtherTenant, 0x02, 99))
	require.NoError(t, err)
	assert.False(t, advanced, "another tenant's counter does not replace the endpoint's")

	key, err := keys.Get(ctx, applicationLayerTenant, endpointID)
	require.NoError(t, err)
	assert.Equal(t, *session(applicationLayerTenant, 0x01, 5, 0xA1), *key, "another tenant's session does not replace the endpoint's")
	count, err := counters.Get(ctx, applicationLayerTenant, endpointID, models.PacketCounterNetwork)
	require.NoError(t, err)
	assert.Equal(t, *counter(applicationLayerTenant, 0x01, 10), *count)
}
