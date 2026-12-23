package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/Kiloiot/kilo-service-center/pkg/logger"

	"github.com/Kiloiot/kilo-service-center/pkg/clock"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

// setupSystemEventsTestDB creates a test database with testcontainers
func setupSystemEventsTestDB(t *testing.T) *sqlx.DB {
	db, cleanup := SetupPostgresContainer(t)
	t.Cleanup(cleanup)
	return db
}

// createSystemEventsTestTenant inserts a tenant for system events tests
func createSystemEventsTestTenant(t *testing.T, db *sqlx.DB, id int64, name string) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO tenants (id, name, created_at, updated_at)
                       VALUES ($1, $2, NOW(), NOW()) ON CONFLICT (id) DO NOTHING`, id, name)
	require.NoError(t, err, "Failed to create test tenant")
}

// insertTestEvent inserts a test system event directly into the database
func insertTestEvent(t *testing.T, db *sqlx.DB, tenantID int64, eventType, category, title string, occurredAt time.Time, data map[string]interface{}) {
	t.Helper()

	dataJSON, err := json.Marshal(data)
	require.NoError(t, err, "Failed to marshal event data")

	_, err = db.Exec(`
		INSERT INTO system_events (
			tenant_id, event_type, event_category, severity,
			source_type, source_name, title, description,
			data, status, occurred_at, recorded_at
		) VALUES ($1, $2, $3, 'info', 'service_center', 'test', $4, 'Test event', $5, 'new', $6, NOW())
	`, tenantID, eventType, category, title, dataJSON, occurredAt)
	require.NoError(t, err, "Failed to insert test event")
}

// TestGetEvents_TenantIsolation verifies that events are filtered by tenant_id
func TestGetEvents_TenantIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := setupSystemEventsTestDB(t)
	defer func() { _ = db.Close() }()

	const tenantA = int64(100)
	const tenantB = int64(200)

	createSystemEventsTestTenant(t, db, tenantA, "TenantA")
	createSystemEventsTestTenant(t, db, tenantB, "TenantB")

	now := time.Now()

	// Insert events for both tenants
	insertTestEvent(t, db, tenantA, "endpoint.attached", "endpoint", "EP Attached A1", now, nil)
	insertTestEvent(t, db, tenantA, "endpoint.attached", "endpoint", "EP Attached A2", now.Add(-1*time.Second), nil)
	insertTestEvent(t, db, tenantB, "endpoint.attached", "endpoint", "EP Attached B1", now, nil)

	store := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get())
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()

	// Query for tenant A only
	events, err := store.GetEvents(ctx, models.SystemEventFilter{
		TenantID: "100",
		Limit:    testEventQueryLimit,
	})
	require.NoError(t, err)
	assert.Len(t, events, 2, "Should return exactly 2 events for tenant A")

	// Verify all returned events belong to tenant A
	for _, e := range events {
		assert.Equal(t, "100", e.TenantID, "All events should belong to tenant A")
	}

	// Query for tenant B only
	eventsB, err := store.GetEvents(ctx, models.SystemEventFilter{
		TenantID: "200",
		Limit:    testEventQueryLimit,
	})
	require.NoError(t, err)
	assert.Len(t, eventsB, 1, "Should return exactly 1 event for tenant B")
	assert.Equal(t, "200", eventsB[0].TenantID, "Event should belong to tenant B")
}

// TestGetEvents_SinceFilter verifies that the Since filter works correctly
func TestGetEvents_SinceFilter(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := setupSystemEventsTestDB(t)
	defer func() { _ = db.Close() }()

	const tenantID = int64(300)
	createSystemEventsTestTenant(t, db, tenantID, "SinceFilterTest")

	now := time.Now()

	// Insert events at different times
	insertTestEvent(t, db, tenantID, "event.old", "system", "Old Event", now.Add(-60*time.Second), nil)
	insertTestEvent(t, db, tenantID, "event.medium", "system", "Medium Event", now.Add(-30*time.Second), nil)
	insertTestEvent(t, db, tenantID, "event.recent", "system", "Recent Event", now.Add(-10*time.Second), nil)

	store := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get())
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()

	// Query events since 20 seconds ago
	since := now.Add(-20 * time.Second)
	events, err := store.GetEvents(ctx, models.SystemEventFilter{
		TenantID: "300",
		Since:    &since,
		Limit:    testEventQueryLimit,
	})
	require.NoError(t, err)
	assert.Len(t, events, 1, "Should return only the recent event")
	assert.Equal(t, "Recent Event", events[0].Title)
}

// TestGetEvents_LimitFilter verifies that the Limit filter works correctly
func TestGetEvents_LimitFilter(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := setupSystemEventsTestDB(t)
	defer func() { _ = db.Close() }()

	const tenantID = int64(400)
	createSystemEventsTestTenant(t, db, tenantID, "LimitFilterTest")

	now := time.Now()

	// Insert 10 events
	for i := 0; i < 10; i++ {
		insertTestEvent(t, db, tenantID, "event.test", "system", "Event", now.Add(-time.Duration(i)*time.Second), nil)
	}

	store := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get())
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()

	// Query with limit of 3
	events, err := store.GetEvents(ctx, models.SystemEventFilter{
		TenantID: "400",
		Limit:    testEventLimitFilterValue,
	})
	require.NoError(t, err)
	assert.Len(t, events, 3, "Should return exactly 3 events")
}

// TestGetEvents_CombinedFilters verifies multiple filters work together
func TestGetEvents_CombinedFilters(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := setupSystemEventsTestDB(t)
	defer func() { _ = db.Close() }()

	const tenantID = int64(500)
	createSystemEventsTestTenant(t, db, tenantID, "CombinedFilterTest")

	now := time.Now()

	// Insert events with different categories
	insertTestEvent(t, db, tenantID, "event.old", "endpoint", "Old Endpoint", now.Add(-60*time.Second), nil)
	insertTestEvent(t, db, tenantID, "event.recent", "endpoint", "Recent Endpoint", now.Add(-10*time.Second), nil)
	insertTestEvent(t, db, tenantID, "event.recent", "system", "Recent System", now.Add(-5*time.Second), nil)

	store := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get())
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()

	// Query: tenant + since + category
	since := now.Add(-20 * time.Second)
	events, err := store.GetEvents(ctx, models.SystemEventFilter{
		TenantID:   "500",
		Since:      &since,
		Categories: []string{"endpoint"},
		Limit:      testEventQueryLimit,
	})
	require.NoError(t, err)
	assert.Len(t, events, 1, "Should return only recent endpoint event")
	assert.Equal(t, "Recent Endpoint", events[0].Title)
}

// TestGetEvents_EmptyResult verifies empty result handling
func TestGetEvents_EmptyResult(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := setupSystemEventsTestDB(t)
	defer func() { _ = db.Close() }()

	const tenantID = int64(600)
	createSystemEventsTestTenant(t, db, tenantID, "EmptyResultTest")

	store := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get())
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()

	// Query for non-existent tenant
	events, err := store.GetEvents(ctx, models.SystemEventFilter{
		TenantID: "999999",
		Limit:    testEventQueryLimit,
	})
	require.NoError(t, err, "Should not error on empty result")
	assert.Empty(t, events, "Should return empty slice, not nil")
}

// TestGetEvents_InvalidTenantID verifies error handling for invalid tenant ID
func TestGetEvents_InvalidTenantID(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := setupSystemEventsTestDB(t)
	defer func() { _ = db.Close() }()

	store := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get())
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()

	// Query with invalid tenant ID (non-numeric)
	_, err := store.GetEvents(ctx, models.SystemEventFilter{
		TenantID: "not-a-number",
		Limit:    testEventQueryLimit,
	})
	assert.Error(t, err, "Should error on invalid tenant ID format")
	assert.Contains(t, err.Error(), "invalid tenant ID format")
}

// TestGetEvents_JSONBDataUnmarshal verifies JSONB data is correctly returned
func TestGetEvents_JSONBDataUnmarshal(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := setupSystemEventsTestDB(t)
	defer func() { _ = db.Close() }()

	const tenantID = int64(700)
	createSystemEventsTestTenant(t, db, tenantID, "JSONBTest")

	now := time.Now()

	// Insert event with complex JSONB data
	testData := map[string]interface{}{
		"epEui":     "0102030405060708",
		"shAddr":    uint32(1234),
		"success":   true,
		"timestamp": now.Unix(),
	}
	insertTestEvent(t, db, tenantID, "endpoint.attached", "endpoint", "EP Attached", now, testData)

	store := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get())
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()

	events, err := store.GetEvents(ctx, models.SystemEventFilter{
		TenantID: "700",
		Limit:    testEventQueryLimit,
	})
	require.NoError(t, err)
	require.Len(t, events, 1)

	// Verify Details field contains the JSONB data
	assert.NotNil(t, events[0].Details, "Details should be populated")

	var data map[string]interface{}
	err = json.Unmarshal(events[0].Details, &data)
	require.NoError(t, err, "Should unmarshal Details to map")
	assert.Equal(t, "0102030405060708", data["epEui"])
	assert.Equal(t, true, data["success"])
}

// TestGetEvents_OrderByDefault verifies default ordering is occurred_at DESC
func TestGetEvents_OrderByDefault(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := setupSystemEventsTestDB(t)
	defer func() { _ = db.Close() }()

	const tenantID = int64(800)
	createSystemEventsTestTenant(t, db, tenantID, "OrderByTest")

	now := time.Now()

	// Insert events in reverse chronological order
	insertTestEvent(t, db, tenantID, "event.oldest", "system", "Oldest", now.Add(-3*time.Second), nil)
	insertTestEvent(t, db, tenantID, "event.middle", "system", "Middle", now.Add(-2*time.Second), nil)
	insertTestEvent(t, db, tenantID, "event.newest", "system", "Newest", now.Add(-1*time.Second), nil)

	store := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get())
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()

	events, err := store.GetEvents(ctx, models.SystemEventFilter{
		TenantID: "800",
		Limit:    testEventQueryLimit,
	})
	require.NoError(t, err)
	require.Len(t, events, 3)

	// Verify order is DESC (newest first)
	assert.Equal(t, "Newest", events[0].Title)
	assert.Equal(t, "Middle", events[1].Title)
	assert.Equal(t, "Oldest", events[2].Title)
}

// TestGetEvents_CreateEventRoundtrip verifies CreateEvent and GetEvents work together
func TestGetEvents_CreateEventRoundtrip(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := setupSystemEventsTestDB(t)
	defer func() { _ = db.Close() }()

	const tenantID = int64(900)
	createSystemEventsTestTenant(t, db, tenantID, "RoundtripTest")

	store := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get())
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()

	// Create event using the store's CreateEvent method
	now := time.Now()
	event := &models.SystemEvent{
		TenantID:    "900",
		EventType:   testEventTypeRoundtrip,
		Category:    "system",
		Severity:    "info",
		SourceType:  "service_center",
		SourceName:  "test",
		Title:       "Roundtrip Test Event",
		Description: "Testing CreateEvent and GetEvents together",
		Details:     json.RawMessage(`{"testKey": "testValue"}`),
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	err := store.CreateEvent(ctx, event)
	require.NoError(t, err, "CreateEvent should succeed")

	// Retrieve the event
	events, err := store.GetEvents(ctx, models.SystemEventFilter{
		TenantID: "900",
		Limit:    testEventQueryLimit,
	})
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, "Roundtrip Test Event", events[0].Title)
}

func TestCreateEvent_RejectsAnEventWithoutATenant(t *testing.T) {
	store := NewSystemEventStore(nil, clock.SystemClock{}, logger.Get())
	err := store.CreateEvent(testutil.TestContext(), &models.SystemEvent{
		EventType: testEventTypeRoundtrip, Category: "system", Severity: "info", Title: "No tenant",
	})
	assert.ErrorIs(t, err, errTextTenantIDRequired, "an event is never filed under an invented tenant")
}

// TestGetEvents_MultipleCategories_IncludesProtocol verifies that category filtering
// works correctly with protocol categories (scaci, bssci, protocol)
func TestGetEvents_MultipleCategories_IncludesProtocol(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := setupSystemEventsTestDB(t)
	defer func() { _ = db.Close() }()

	const tenantID = int64(950)
	createSystemEventsTestTenant(t, db, tenantID, "ProtocolCategoryTest")

	now := time.Now()

	// Insert events with different categories including protocol categories
	insertTestEvent(t, db, tenantID, "test.scaci", models.EventCategorySCACI, "SCACI Event", now, nil)
	insertTestEvent(t, db, tenantID, "test.bssci", models.EventCategoryBSSCI, "BSSCI Event", now.Add(-1*time.Second), nil)
	insertTestEvent(t, db, tenantID, "test.protocol", models.EventCategoryProtocol, "Protocol Event", now.Add(-2*time.Second), nil)
	insertTestEvent(t, db, tenantID, "test.message", models.EventCategoryMessage, "Message Event", now.Add(-3*time.Second), nil)

	store := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get())
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()

	// Filter by protocol categories only
	events, err := store.GetEvents(ctx, models.SystemEventFilter{
		TenantID:   "950",
		Categories: []string{models.EventCategorySCACI, models.EventCategoryBSSCI, models.EventCategoryProtocol},
		Limit:      testEventQueryLimit,
	})
	require.NoError(t, err)
	assert.Len(t, events, 3, "Should return 3 events matching protocol categories")

	// Verify returned categories
	categories := make(map[string]bool)
	for _, e := range events {
		categories[e.Category] = true
	}
	assert.True(t, categories[models.EventCategorySCACI], "Should include scaci event")
	assert.True(t, categories[models.EventCategoryBSSCI], "Should include bssci event")
	assert.True(t, categories[models.EventCategoryProtocol], "Should include protocol event")
	assert.False(t, categories[models.EventCategoryMessage], "Should not include message event")
}

// TestGetEvents_ReturnsActingUser pins the audit trail: an operator action
// reads back with the user who performed it, a service-raised event with none.
func TestGetEvents_ReturnsActingUser(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := setupSystemEventsTestDB(t)
	defer func() { _ = db.Close() }()

	const tenantID = int64(960)
	const actor = "7a1d9c52-4f0e-4b8e-9d7a-3f2c1b0e5d44"
	createSystemEventsTestTenant(t, db, tenantID, "ActingUserTest")

	store := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get())
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()

	now := time.Now()
	require.NoError(t, store.CreateEvent(ctx, &models.SystemEvent{
		TenantID:   "960",
		EventType:  models.EventTypeDownlinkQueued,
		Category:   models.EventCategoryAudit,
		Severity:   models.EventSeverityInfo,
		SourceType: models.SourceTypeEndpoint,
		SourceName: "70B3D56770111505",
		UserID:     actor,
		Title:      models.EventTitleDownlinkQueued,
		CreatedAt:  now,
	}))
	insertTestEvent(t, db, tenantID, models.EventTypeServiceStarted, models.EventCategorySystem, "Service started", now.Add(-time.Second), nil)

	events, err := store.GetEvents(ctx, models.SystemEventFilter{TenantID: "960", Limit: testEventQueryLimit})
	require.NoError(t, err)
	require.Len(t, events, 2)
	assert.Equal(t, actor, events[0].UserID, "an operator action names its actor")
	assert.Empty(t, events[1].UserID, "a service-raised event has no actor")
}

// TestGetEvents_ResolvesTheActorEmailWithinTheTenant pins the actor email's
// tenant boundary: an actor who belongs or belonged to an organization of the
// event's tenant is named by email, while a member of another tenant only, or
// a user of no organization, stays an id.
func TestGetEvents_ResolvesTheActorEmailWithinTheTenant(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := setupSystemEventsTestDB(t)
	defer func() { _ = db.Close() }()

	const tenantA, tenantB = int64(970), int64(971)
	createSystemEventsTestTenant(t, db, tenantA, "ActorEmailTenantA")
	createSystemEventsTestTenant(t, db, tenantB, "ActorEmailTenantB")
	orgA, orgB := uuid.New(), uuid.New()
	for org, tenant := range map[uuid.UUID]int64{orgA: tenantA, orgB: tenantB} {
		_, err := db.Exec(`INSERT INTO organizations (org_id, tenant_id, name) VALUES ($1, $2, $3)`, org, tenant, org.String())
		require.NoError(t, err)
	}
	colleague, former, foreigner, outsider := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for user, email := range map[uuid.UUID]string{
		colleague: "colleague@tenant-a.example",
		former:    "former@tenant-a.example",
		foreigner: "foreigner@tenant-b.example",
		outsider:  "outsider@example",
	} {
		_, err := db.Exec(`INSERT INTO users (id, email) VALUES ($1, $2)`, user, email)
		require.NoError(t, err)
	}
	for user, org := range map[uuid.UUID]uuid.UUID{colleague: orgA, foreigner: orgB} {
		_, err := db.Exec(`INSERT INTO organization_members (org_id, user_id) VALUES ($1, $2)`, org, user)
		require.NoError(t, err)
	}
	_, err := db.Exec(`INSERT INTO organization_members (org_id, user_id, status) VALUES ($1, $2, 'removed')`, orgA, former)
	require.NoError(t, err)

	store := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get())
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()
	now := time.Now()
	for i, actor := range []uuid.UUID{colleague, former, foreigner, outsider} {
		require.NoError(t, store.CreateEvent(ctx, &models.SystemEvent{
			TenantID:   "970",
			EventType:  models.EventTypeDownlinkQueued,
			Category:   models.EventCategoryAudit,
			Severity:   models.EventSeverityInfo,
			SourceType: models.SourceTypeEndpoint,
			UserID:     actor.String(),
			Title:      models.EventTitleDownlinkQueued,
			CreatedAt:  now.Add(-time.Duration(i) * time.Second),
		}))
	}

	events, err := store.GetEvents(ctx, models.SystemEventFilter{TenantID: "970", Limit: testEventQueryLimit})
	require.NoError(t, err)
	require.Len(t, events, 4)
	emails := map[string]string{}
	for _, e := range events {
		emails[e.UserID] = e.UserEmail
	}
	assert.Equal(t, "colleague@tenant-a.example", emails[colleague.String()], "a member of the tenant is named by email")
	assert.Equal(t, "former@tenant-a.example", emails[former.String()], "a removed member stays named on the events they caused")
	assert.Empty(t, emails[foreigner.String()], "another tenant's user never reveals an email")
	assert.Empty(t, emails[outsider.String()], "a user of no organization of the tenant never reveals an email")
}

// TestGetEvents_LegacyStoredAt verifies an event stored before migration 000185,
// which keeps stored_at at -infinity, is listed instead of failing the page.
func TestGetEvents_LegacyStoredAt(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := setupSystemEventsTestDB(t)
	defer func() { _ = db.Close() }()

	const tenantID = int64(701)
	createSystemEventsTestTenant(t, db, tenantID, "LegacyStoredAt")

	now := time.Now()
	insertTestEvent(t, db, tenantID, "endpoint.attached", "endpoint", "Legacy", now.Add(-time.Hour), map[string]interface{}{})
	insertTestEvent(t, db, tenantID, "endpoint.attached", "endpoint", "Current", now, map[string]interface{}{})
	_, err := db.Exec(`UPDATE system_events SET stored_at = '-infinity' WHERE tenant_id = $1 AND title = 'Legacy'`, tenantID)
	require.NoError(t, err)

	store := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get())
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()

	events, err := store.GetEvents(ctx, models.SystemEventFilter{TenantID: "701", Limit: testEventQueryLimit})
	require.NoError(t, err)
	require.Len(t, events, 2)
	assert.False(t, events[0].StoredAt.IsZero(), "a current event keeps its stored time")
	assert.True(t, events[1].StoredAt.IsZero(), "a legacy event reports no stored time")

	for _, since := range []time.Time{time.Unix(0, 0), events[1].StoredAt.Add(-time.Second)} {
		stored, err := store.GetEvents(ctx, models.SystemEventFilter{
			TenantID: "701", Limit: testEventQueryLimit, StoredSince: &since, OrderBy: models.EventOrderByStored,
		})
		require.NoError(t, err)
		require.Len(t, stored, 1, "a legacy event is before every bound, %s included", since)
		assert.Equal(t, "Current", stored[0].Title)
	}
}

// planNode is the part of a PostgreSQL JSON plan that says how often a subquery ran.
type planNode struct {
	Parent string     `json:"Parent Relationship"`
	Loops  int        `json:"Actual Loops"`
	Plans  []planNode `json:"Plans"`
}

// subPlanParent marks a subquery that runs once per row of the node above it.
const subPlanParent = "SubPlan"

func (n planNode) subPlanLoops() int {
	loops := 0
	if n.Parent == subPlanParent {
		loops = n.Loops
	}
	for _, child := range n.Plans {
		loops = max(loops, child.subPlanLoops())
	}
	return loops
}

// TestGetEvents_ResolvesActorEmailsOfThePageOnly verifies the events before a
// page cost no actor lookup, so the oldest page of a large log opens in time.
func TestGetEvents_ResolvesActorEmailsOfThePageOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := setupSystemEventsTestDB(t)
	defer func() { _ = db.Close() }()

	const (
		tenantID = int64(702)
		total    = 30
		pageSize = 5
	)
	createSystemEventsTestTenant(t, db, tenantID, "ActorEmailsOfThePage")
	now := time.Now()
	for i := range total {
		insertTestEvent(t, db, tenantID, "endpoint.attached", "endpoint", fmt.Sprintf("Event %02d", i), now.Add(-time.Duration(i)*time.Minute), map[string]interface{}{})
	}
	_, err := db.Exec(`UPDATE system_events SET user_id = $2 WHERE tenant_id = $1`, tenantID, uuid.NewString())
	require.NoError(t, err)

	filter := models.SystemEventFilter{TenantID: "702", Limit: pageSize, Offset: total - pageSize}
	query, args, err := eventListQuery(filter)
	require.NoError(t, err)
	var plan []byte
	require.NoError(t, db.QueryRow("EXPLAIN (ANALYZE, FORMAT JSON) "+query, args...).Scan(&plan))
	var explained []struct {
		Plan planNode `json:"Plan"`
	}
	require.NoError(t, json.Unmarshal(plan, &explained))
	require.Len(t, explained, 1)
	assert.Equal(t, pageSize, explained[0].Plan.subPlanLoops(), "one actor lookup per listed event: %s", plan)

	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()
	events, err := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get()).GetEvents(ctx, filter)
	require.NoError(t, err)
	titles := make([]string, 0, len(events))
	for _, event := range events {
		titles = append(titles, event.Title)
	}
	assert.Equal(t, []string{"Event 25", "Event 26", "Event 27", "Event 28", "Event 29"}, titles, "the page keeps its order")
}

// The deepest page of a tenant's events is cut from the order index alone,
// without reading the table rows it skips.
func TestGetEvents_DeepPageIsCutFromTheOrderIndex(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db := setupSystemEventsTestDB(t)
	const (
		tenantID = 703
		total    = 5000
		pageSize = 25
	)
	createSystemEventsTestTenant(t, db, tenantID, "DeepPageFromIndex")
	_, err := db.Exec(`INSERT INTO system_events (
			tenant_id, event_type, event_category, severity, source_type, source_name,
			title, description, data, status, occurred_at, recorded_at)
		SELECT $1, 'endpoint.attached', 'endpoint', 'info', 'service_center', 'test',
			'Event ' || n, repeat('x', 200), '{}'::jsonb, 'new',
			NOW() - make_interval(secs => n), NOW()
		FROM generate_series(1, $2::int) AS n`, tenantID, total)
	require.NoError(t, err)
	_, err = db.Exec(`VACUUM ANALYZE system_events`)
	require.NoError(t, err)

	query, args, err := eventListQuery(models.SystemEventFilter{TenantID: "703", Limit: pageSize, Offset: total - pageSize})
	require.NoError(t, err)
	var plan string
	rows, err := db.Query("EXPLAIN "+query, args...)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	for rows.Next() {
		var line string
		require.NoError(t, rows.Scan(&line))
		plan += line + "\n"
	}
	require.NoError(t, rows.Err())
	assert.Contains(t, plan, "Index Only Scan using idx_system_events_tenant_order")
}

// A deep, filtered page of one tenant lists exactly that tenant's matching
// events, in order, while another tenant holds events of the same kind and time.
func TestGetEvents_DeepFilteredPageKeepsToItsTenant(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db := setupSystemEventsTestDB(t)
	const (
		tenantA  = int64(710)
		tenantB  = int64(720)
		perKind  = 30
		pageSize = 5
		offset   = 20
	)
	createSystemEventsTestTenant(t, db, tenantA, "DeepPageTenantA")
	createSystemEventsTestTenant(t, db, tenantB, "DeepPageTenantB")
	now := time.Now()
	for n := 1; n <= perKind; n++ {
		at := now.Add(-time.Duration(n) * time.Second)
		insertTestEvent(t, db, tenantA, "endpoint.attached", "endpoint", fmt.Sprintf("A %d", n), at, nil)
		insertTestEvent(t, db, tenantA, "user.login", "security", fmt.Sprintf("A security %d", n), at, nil)
		insertTestEvent(t, db, tenantB, "endpoint.attached", "endpoint", fmt.Sprintf("B %d", n), at, nil)
	}

	store := NewSystemEventStore(db.DB, clock.SystemClock{}, logger.Get())
	ctx, cancel := context.WithTimeout(testutil.TestContext(), testContextTimeout)
	defer cancel()
	events, err := store.GetEvents(ctx, models.SystemEventFilter{
		TenantID:   strconv.FormatInt(tenantA, 10),
		Categories: []string{"endpoint"},
		Limit:      pageSize,
		Offset:     offset,
	})
	require.NoError(t, err)

	var titles []string
	for _, e := range events {
		assert.Equal(t, strconv.FormatInt(tenantA, 10), e.TenantID)
		titles = append(titles, e.Title)
	}
	assert.Equal(t, []string{"A 21", "A 22", "A 23", "A 24", "A 25"}, titles)
}
