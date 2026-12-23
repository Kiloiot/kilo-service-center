package postgres

import (
	"testing"
	"time"

	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fixedOperationClock pins the repository clock to one instant.
type fixedOperationClock struct{ now time.Time }

func (c fixedOperationClock) Now() time.Time { return c.now }

func TestOperationStatus_WindowFollowsTheInjectedClock(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db := SetupTestDB(t)
	appClock := fixedOperationClock{now: time.Date(2020, 1, 15, 12, 0, 0, 0, time.UTC)}
	createTestTenant(t, db, 1, "OperationsWindow")
	insertEndpoint(t, db, EndpointInsertParams{ID: 4343, EpEUI: 0x70B3D56770114343, Name: "Window EP", TenantID: 1})
	_, err := db.Exec(`
		INSERT INTO system_events (tenant_id, event_category, event_type, title, occurred_at, data)
		VALUES
			(1, $1, 'endpoint_attached', 'Inside the window', $2, $4),
			(1, $1, 'endpoint_detached', 'Outside the window', $3, $4)
	`, testEventCategoryBSSCI, appClock.now.Add(-time.Hour), appClock.now.Add(-testEventWindow-time.Hour),
		`{"epEui": "70B3D56770114343"}`)
	require.NoError(t, err)

	events, err := NewOperationStatusRepository(db, appClock).GetEndpointOperationsByID(
		testutil.TestContext(), 4343, 1, []string{testEventCategoryBSSCI}, testEventWindow, 10, 0)
	require.NoError(t, err)
	require.Len(t, events, 1, "only the event inside the window measured from the injected clock")
	assert.Equal(t, "endpoint_attached", events[0].EventType)
}

// TestGetEndpointOperationsByID_FindsEvents verifies endpoint operation search by EUI
func TestGetEndpointOperationsByID_FindsEvents(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := SetupTestDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("failed to close db: %v", err)
		}
	}()

	// Insert test endpoint with known EUI
	testEndpointID := int64(12345)
	CleanupTestData(t, db, "endpoints", "id", "12345")
	defer CleanupTestData(t, db, "endpoints", "id", "12345")

	insertEndpoint(t, db, EndpointInsertParams{
		ID:       12345,
		EpEUI:    0x0000000012345678,
		Name:     "Test EP 12345",
		TenantID: 1,
	})

	// Insert test events with EUI hex string
	CleanupTestData(t, db, "system_events", "data::text", "%0000000012345678%")
	defer CleanupTestData(t, db, "system_events", "data::text", "%0000000012345678%")

	_, err := db.Exec(`
		INSERT INTO system_events (tenant_id, event_category, event_type, title, description, occurred_at, data)
		VALUES
			(1, $1, 'endpoint_attached', 'Endpoint attached', 'Successful attach', NOW() - interval '1 hour', '{"eui": "0000000012345678"}'),
			(1, $1, 'downlink_queued', 'Downlink queued', 'DL queued', NOW() - interval '30 minutes', '{"eui": "0000000012345678"}')
	`, testEventCategoryBSSCI)
	require.NoError(t, err)

	repo := NewOperationStatusRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	// Test: Search by endpoint ID (with tenant) should find events by EUI
	events, err := repo.GetEndpointOperationsByID(
		ctx,
		testEndpointID,
		1, // tenant ID
		[]string{testEventCategoryBSSCI},
		testEventWindow,
		10,
		0, // offset
	)

	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(events), 2, "Should find at least 2 events for endpoint")
}

// TestGetEndpointOperationsByID_NoResults verifies empty result handling
func TestGetEndpointOperationsByID_NoResults(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := SetupTestDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("failed to close db: %v", err)
		}
	}()

	repo := NewOperationStatusRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	// Test: Non-existent endpoint should return ErrNotFound (not found for tenant)
	_, err := repo.GetEndpointOperationsByID(
		ctx,
		99999, // Non-existent
		1,     // tenant ID
		[]string{testEventCategoryBSSCI},
		testEventWindow,
		10,
		0, // offset
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}

// TestGetEndpointOperationsByID_TenantIsolation verifies tenant isolation
func TestGetEndpointOperationsByID_TenantIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := SetupTestDB(t)
	defer func() { _ = db.Close() }()
	repo := NewOperationStatusRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	// Create tenants first
	_, err := db.Exec(`
		INSERT INTO tenants (id, name, description, status, created_at, updated_at)
		VALUES
			(1, 'Tenant1', 'Test tenant 1', 'active', NOW(), NOW()),
			(2, 'Tenant2', 'Test tenant 2', 'active', NOW(), NOW())
		ON CONFLICT (id) DO NOTHING
	`)
	require.NoError(t, err)
	defer CleanupTestData(t, db, "tenants", "name", "Tenant1")
	defer CleanupTestData(t, db, "tenants", "name", "Tenant2")

	// Insert endpoint for tenant 1
	insertEndpoint(t, db, EndpointInsertParams{
		ID:       999,
		EpEUI:    0x0000000000000999,
		Name:     "Test EP",
		TenantID: 1,
	})
	defer CleanupTestData(t, db, "endpoints", "id", "999")

	// Insert event for this endpoint
	_, err = db.Exec(`
		INSERT INTO system_events (tenant_id, event_category, event_type, title, description, occurred_at, data)
		VALUES (1, $1, 'attach', 'Test', 'Test event for tenant isolation', NOW(), '{"eui": "0000000000000999"}')
	`, testEventCategoryBSSCI)
	require.NoError(t, err)
	defer CleanupTestData(t, db, "system_events", "title", "Test")

	// Test: Tenant 1 should see events
	events, err := repo.GetEndpointOperationsByID(ctx, 999, 1,
		[]string{testEventCategoryBSSCI}, testEventWindow, 10, 0)
	require.NoError(t, err)
	assert.NotEmpty(t, events)

	// Test: Tenant 2 should get ErrNotFound (cross-tenant access blocked)
	_, err = repo.GetEndpointOperationsByID(ctx, 999, 2,
		[]string{testEventCategoryBSSCI}, testEventWindow, 10, 0)
	require.Error(t, err)
	// Note: Using strings.Contains because errors.ErrNotFound may be wrapped
	assert.Contains(t, err.Error(), "not found")
}

// TestGetEndpointOperationsByID_LeavesOutAnotherTenantsEvents: an event of
// another tenant that mentions the endpoint, as the owner of the station
// that heard it records one, is not the endpoint's tenant's to read.
func TestGetEndpointOperationsByID_LeavesOutAnotherTenantsEvents(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db := SetupTestDB(t)
	createTestTenant(t, db, 1, "OperationsOwner")
	createTestTenant(t, db, 2, "OperationsStationOwner")
	insertEndpoint(t, db, EndpointInsertParams{ID: 4242, EpEUI: 0x70B3D56770114242, Name: "Shared radio EP", TenantID: 1})
	_, err := db.Exec(`
		INSERT INTO system_events (tenant_id, event_category, event_type, title, occurred_at, data)
		VALUES
			(1, $1, 'endpoint_attached', 'Own attach', NOW() - interval '1 hour', '{"epEui": "70B3D56770114242"}'),
			(2, $1, 'endpoint_detach_refused', 'Station owner event', NOW() - interval '30 minutes',
				'{"epEui": "70B3D56770114242", "bsEui": "70B3D59CD0004242"}')
	`, testEventCategoryBSSCI)
	require.NoError(t, err)

	events, err := NewOperationStatusRepository(db, clock.SystemClock{}).GetEndpointOperationsByID(
		testutil.TestContext(), 4242, 1, []string{testEventCategoryBSSCI}, testEventWindow, 10, 0)

	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, "endpoint_attached", events[0].EventType)
}
