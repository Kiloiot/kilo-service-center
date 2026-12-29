package postgres

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/testsupport"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	stationStateTenant    = int64(731)
	stationStateStationID = int64(731)
	stationStatePageSize  = 3
)

type stationStateFixture struct {
	db        *sqlx.DB
	repo      *EndPointRepository
	sessionID int64
}

func newStationStateFixture(t *testing.T) stationStateFixture {
	t.Helper()
	db := setupEndpointTestDB(t)
	orgID := uuid.New()
	createTestTenant(t, db, stationStateTenant, "TestTenant731")
	createTestOrganization(t, db, orgID, stationStateTenant, "TestOrg731")
	createTestBaseStation(t, db, stationStateStationID, 0x0102030405060731, stationStateTenant, "TestBS-StationState")
	sessions := NewBaseStationSessionRepository(db, clock.SystemClock{}, logger.Get())
	session := sessionOwnershipFixture{repo: sessions, tenantID: stationStateTenant, orgID: orgID}.
		create(t, stationStateStationID, "TestStationState-Conn", models.EUI{0x4B, 0x43})
	repo := NewEndPointRepository(db, testsupport.TestCipher(), testutil.NewFakeClock(time.Date(2027, time.March, 1, 9, 0, 0, 0, time.UTC)), logger.Get())
	return stationStateFixture{db: db, repo: repo, sessionID: session.ID}
}

func (f stationStateFixture) endpoint(t *testing.T, last byte, status string) *models.EndPoint {
	t.Helper()
	endpoint := &models.EndPoint{
		EUI: models.EUI{0, 0, 0, 0, 0, 0, 0x73, last}, Name: "StationState", TenantID: stationStateTenant, EPClass: "A",
		Tags: make(map[string]string), NwkSnKey: make([]byte, 16),
	}
	require.NoError(t, f.repo.Create(testutil.TestContext(), endpoint))
	if status != "" {
		_, err := f.repo.RestateEndpointStatus(testutil.TestContext(), stationStateTenant, endpoint.ID, status)
		require.NoError(t, err)
	}
	read, err := f.repo.GetByID(testutil.TestContext(), endpoint.ID, stationStateTenant)
	require.NoError(t, err)
	return read
}

func (f stationStateFixture) confirmation(endpoint *models.EndPoint, decision models.AttachmentDecision) models.StationConfirmation {
	return models.StationConfirmation{
		BaseStationSessionID: f.sessionID, TenantID: endpoint.TenantID, EndpointID: endpoint.ID, Decision: decision,
		DecidedAt: endpoint.AttachmentChangedAt, SetupNumber: endpoint.SetupNumber, SessionNumber: endpoint.SessionNumber,
	}
}

// A station's answer counts only for exactly the decision, setup and session the endpoint holds now,
// and it is new only once.
func TestStationAnswerConfirmsOnlyTheDecisionTheEndpointHolds(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	f := newStationStateFixture(t)
	ctx := testutil.TestContext()
	attached := f.endpoint(t, 0x01, models.EndpointStatusAttached)

	recorded, err := f.repo.ConfirmStationAttachment(ctx, f.confirmation(attached, models.DecisionAttached))
	require.NoError(t, err)
	assert.True(t, recorded, "the first answer for the standing decision is new")
	recorded, err = f.repo.ConfirmStationAttachment(ctx, f.confirmation(attached, models.DecisionAttached))
	require.NoError(t, err)
	assert.False(t, recorded, "the same answer again is not new")

	_, err = f.repo.RestateEndpointStatus(ctx, stationStateTenant, attached.ID, models.EndpointStatusAttached)
	require.NoError(t, err)
	recorded, err = f.repo.ConfirmStationAttachment(ctx, f.confirmation(attached, models.DecisionAttached))
	require.NoError(t, err)
	assert.False(t, recorded, "an answer for a decision the endpoint restated since confirms nothing")

	_, err = f.db.ExecContext(ctx, `UPDATE endpoints SET setup_number = setup_number + 1 WHERE id = $1`, attached.ID)
	require.NoError(t, err)
	current, err := f.repo.GetByID(ctx, attached.ID, stationStateTenant)
	require.NoError(t, err)
	stale := f.confirmation(current, models.DecisionAttached)
	stale.SetupNumber = attached.SetupNumber
	recorded, err = f.repo.ConfirmStationAttachment(ctx, stale)
	require.NoError(t, err)
	assert.False(t, recorded, "an answer for an outdated setup confirms nothing")

	held, err := f.repo.StationAttachmentsOf(ctx, f.sessionID, []int64{attached.ID})
	require.NoError(t, err)
	require.Len(t, held, 1)
	assert.False(t, held[0].Holds(current), "what was confirmed is not the endpoint's present decision")
	assert.True(t, held[0].Holds(attached), "it is the decision that was answered")
}

// A detach answer counts only while the endpoint is still not attached by that decision, so it never
// overwrites a newer attachment's confirmation.
func TestStationDetachAnswerNeverOverwritesANewerAttachment(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	f := newStationStateFixture(t)
	ctx := testutil.TestContext()
	detached := f.endpoint(t, 0x02, models.EndpointStatusDetached)
	_, err := f.repo.RestateEndpointStatus(ctx, stationStateTenant, detached.ID, models.EndpointStatusAttached)
	require.NoError(t, err)
	attached, err := f.repo.GetByID(ctx, detached.ID, stationStateTenant)
	require.NoError(t, err)
	recorded, err := f.repo.ConfirmStationAttachment(ctx, f.confirmation(attached, models.DecisionAttached))
	require.NoError(t, err)
	require.True(t, recorded)

	recorded, err = f.repo.ConfirmStationAttachment(ctx, f.confirmation(detached, models.DecisionDetached))
	require.NoError(t, err)
	assert.False(t, recorded, "the late detach answer is for a decision that is gone")
	held, err := f.repo.StationAttachmentsOf(ctx, f.sessionID, []int64{detached.ID})
	require.NoError(t, err)
	require.Len(t, held, 1)
	assert.Equal(t, models.DecisionAttached, held[0].Decision)
}

// A station that is not to hold an attached endpoint confirms its detach for the decision in force: the row
// records what the station answered, bound to the same decision time, setup and session.
func TestStationConfirmsTheDetachOfAnAttachedEndpointItIsNotToHold(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	f := newStationStateFixture(t)
	ctx := testutil.TestContext()
	attached := f.endpoint(t, 0x03, models.EndpointStatusAttached)

	recorded, err := f.repo.ConfirmStationAttachment(ctx, f.confirmation(attached, models.DecisionDetached))
	require.NoError(t, err)
	assert.True(t, recorded, "the detach of the decision in force is confirmed")
	recorded, err = f.repo.ConfirmStationAttachment(ctx, f.confirmation(attached, models.DecisionDetached))
	require.NoError(t, err)
	assert.False(t, recorded, "and only once")

	for _, status := range []string{models.EndpointStatusDetached, models.EndpointStatusAttached} {
		_, err = f.repo.RestateEndpointStatus(ctx, stationStateTenant, attached.ID, status)
		require.NoError(t, err)
	}
	recorded, err = f.repo.ConfirmStationAttachment(ctx, f.confirmation(attached, models.DecisionDetached))
	require.NoError(t, err)
	assert.False(t, recorded, "an answer for an outdated decision confirms nothing")
}

// The candidates of a session are paged by id and none is skipped when rows change between pages;
// removing the session or the endpoint removes what was confirmed.
func TestStationCandidatesArePagedWithoutSkippingAndFollowTheirOwners(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	f := newStationStateFixture(t)
	ctx := testutil.TestContext()
	var ids []int64
	for i := byte(0); i < 7; i++ {
		ids = append(ids, f.endpoint(t, 0x10+i, models.EndpointStatusAttached).ID)
	}
	detachedKnown := f.endpoint(t, 0x20, models.EndpointStatusDetached)
	f.endpoint(t, 0x21, models.EndpointStatusDetached)

	first, err := f.repo.ListStationCandidates(ctx, f.sessionID, false, 0, stationStatePageSize)
	require.NoError(t, err)
	assert.Equal(t, ids[:3], endpointIDs(first.Endpoints))
	_, err = f.db.ExecContext(ctx, `DELETE FROM endpoints WHERE id = $1`, ids[1])
	require.NoError(t, err)
	var rest []int64
	for after := first.NextAfterID; after != 0; {
		page, listErr := f.repo.ListStationCandidates(ctx, f.sessionID, false, after, stationStatePageSize)
		require.NoError(t, listErr)
		rest = append(rest, endpointIDs(page.Endpoints)...)
		after = page.NextAfterID
	}
	assert.Equal(t, ids[3:], rest, "deleting a row of an earlier page skips no later one")

	recorded, err := f.repo.ConfirmStationAttachment(ctx, f.confirmation(detachedKnown, models.DecisionDetached))
	require.NoError(t, err)
	require.True(t, recorded)
	known, err := f.repo.StationStateKnown(ctx, f.sessionID)
	require.NoError(t, err)
	assert.True(t, known, "a new session holds nothing, so its state is known from the start")
	page, err := f.repo.ListStationCandidates(ctx, f.sessionID, false, 0, listingPageSize)
	require.NoError(t, err)
	assert.Contains(t, endpointIDs(page.Endpoints), detachedKnown.ID, "an endpoint the station confirmed is a candidate whatever its status")
	assert.Len(t, page.Endpoints, 7, "six attached and the confirmed detached; the other detached one is not")
	for _, listed := range page.Endpoints {
		want := models.EndpointStatusAttached
		if listed.ID == detachedKnown.ID {
			want = models.EndpointStatusDetached
		}
		assert.Equal(t, want, listed.EpStatus, "a candidate carries the decision in force")
	}

	unknown, err := f.repo.ListStationCandidates(ctx, f.sessionID, true, 0, listingPageSize)
	require.NoError(t, err)
	assert.Len(t, unknown.Endpoints, 8, "a session without recorded state may still hold any detached endpoint")

	_, err = f.db.ExecContext(ctx, `DELETE FROM basestation_sessions WHERE id = $1`, f.sessionID)
	require.NoError(t, err)
	var rows int
	require.NoError(t, f.db.GetContext(ctx, &rows, `SELECT count(*) FROM station_attachments WHERE basestation_session_id = $1`, f.sessionID))
	assert.Zero(t, rows, "the session takes its confirmations with it")
}

// One confirmed answer does not make the state of a session known: only a synchronization that went
// through every endpoint does, so a broken-off one is repeated in full.
func TestOneConfirmedAnswerDoesNotMakeAStationStateKnown(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	f := newStationStateFixture(t)
	ctx := testutil.TestContext()
	_, err := f.db.ExecContext(ctx, `UPDATE basestation_sessions SET synchronized_at = NULL WHERE id = $1`, f.sessionID)
	require.NoError(t, err)
	attached := f.endpoint(t, 0x30, models.EndpointStatusAttached)
	recorded, err := f.repo.ConfirmStationAttachment(ctx, f.confirmation(attached, models.DecisionAttached))
	require.NoError(t, err)
	require.True(t, recorded)

	known, err := f.repo.StationStateKnown(ctx, f.sessionID)
	require.NoError(t, err)
	assert.False(t, known, "a confirmed row is not knowledge of everything the station holds")

	require.NoError(t, f.repo.MarkStationSynchronized(ctx, f.sessionID))
	known, err = f.repo.StationStateKnown(ctx, f.sessionID)
	require.NoError(t, err)
	assert.True(t, known)
}

// An endpoint removed while the station held it stays known by its EUI until the station answered its detach;
// registered again and attached, the new registration replaces it, registered again and not attached yet, it is still detached.
func TestAnEndpointRemovedWhileAStationHeldItIsStillDetachedThere(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	f := newStationStateFixture(t)
	ctx := testutil.TestContext()
	removed := f.endpoint(t, 0x40, models.EndpointStatusAttached)
	replaced := f.endpoint(t, 0x41, models.EndpointStatusAttached)
	waiting := f.endpoint(t, 0x42, models.EndpointStatusAttached)
	all := []*models.EndPoint{removed, replaced, waiting}
	for _, endpoint := range all {
		recorded, err := f.repo.ConfirmStationAttachment(ctx, f.confirmation(endpoint, models.DecisionAttached))
		require.NoError(t, err)
		require.True(t, recorded)
		_, err = f.db.ExecContext(ctx, `DELETE FROM endpoints WHERE id = $1`, endpoint.ID)
		require.NoError(t, err)
	}
	registerAgain := func(endpoint *models.EndPoint, status string) {
		again := &models.EndPoint{EUI: endpoint.EUI, Name: "StationState", TenantID: stationStateTenant, EPClass: "A",
			Tags: make(map[string]string), NwkSnKey: make([]byte, 16)}
		require.NoError(t, f.repo.Create(ctx, again))
		if status != "" {
			_, err := f.repo.RestateEndpointStatus(ctx, stationStateTenant, again.ID, status)
			require.NoError(t, err)
		}
	}
	registerAgain(replaced, models.EndpointStatusAttached)
	registerAgain(waiting, "")

	gone, err := f.repo.StationRemovedEndpoints(ctx, f.sessionID)
	require.NoError(t, err)
	assert.Equal(t, []models.RemovedStationEndpoint{
		{EUI: removed.EUI, TenantID: stationStateTenant}, {EUI: waiting.EUI, TenantID: stationStateTenant},
	}, gone, "the attached replacement takes over; the one still waiting for its join does not")

	for _, endpoint := range all {
		require.NoError(t, f.repo.ForgetRemovedEndpoint(ctx, f.sessionID, endpoint.EUI))
	}
	gone, err = f.repo.StationRemovedEndpoints(ctx, f.sessionID)
	require.NoError(t, err)
	assert.Empty(t, gone)
	var rows int
	require.NoError(t, f.db.GetContext(ctx, &rows, `SELECT count(*) FROM station_attachments WHERE basestation_session_id = $1`, f.sessionID))
	assert.Equal(t, 1, rows, "the answered removals are forgotten; the row of the attached replacement waits for its own answer")
}

// Every read of the station state works against Postgres without a single row.
func TestStationQueriesReadFromPostgresWithoutRows(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	f := newStationStateFixture(t)
	ctx := testutil.TestContext()

	removed, err := f.repo.StationRemovedEndpoints(ctx, f.sessionID)
	require.NoError(t, err)
	assert.Empty(t, removed)
	held, err := f.repo.StationAttachmentsOf(ctx, f.sessionID, []int64{1, 2})
	require.NoError(t, err)
	assert.Empty(t, held)
	page, err := f.repo.ListStationCandidates(ctx, f.sessionID, true, 0, listingPageSize)
	require.NoError(t, err)
	assert.Empty(t, page.Endpoints)
	require.NoError(t, f.repo.ForgetRemovedEndpoint(ctx, f.sessionID, models.EUI{9}))
	require.NoError(t, f.repo.MarkStationSynchronized(ctx, f.sessionID))
	known, err := f.repo.StationStateKnown(ctx, f.sessionID)
	require.NoError(t, err)
	assert.True(t, known)
}
