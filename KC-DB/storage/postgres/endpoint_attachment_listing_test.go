package postgres

import (
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/testsupport"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const sqlForgetAttachmentChange = `UPDATE endpoints SET attachment_changed_at = NULL WHERE id = $1`

// listingPageSize is large enough that one page holds every test endpoint.
const listingPageSize = 10_000

// endpointIDs lists the ids of the endpoints, in their order.
func endpointIDs(endpoints []*models.EndPoint) []int64 {
	ids := make([]int64, 0, len(endpoints))
	for _, endpoint := range endpoints {
		ids = append(ids, endpoint.ID)
	}
	return ids
}

// All base stations of a service center form one radio network, so the
// attachments a station is sent are listed across every tenant: by status,
// including an attached endpoint whose change time was never recorded, and
// by the time of their change, which only recorded changes have.
func TestEndpointAttachmentsAreListedAcrossTenants(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db := setupEndpointTestDB(t)
	defer func() { _ = db.Close() }() // #nosec G307 -- Test cleanup
	createTestTenant(t, db, updateStatusTestTenant, "TestTenant720")
	createTestTenant(t, db, deleteTestOtherTenant, "TestTenant721")
	cleanupEndpointTestData(t, db, "AcrossTenants%")
	defer cleanupEndpointTestData(t, db, "AcrossTenants%")
	repo := NewEndPointRepository(db, testsupport.TestCipher(), testutil.NewFakeClock(time.Date(2027, time.March, 1, 9, 0, 0, 0, time.UTC)), logger.Get())
	ctx := testutil.TestContext()
	create := func(tenantID int64, last byte, name, status string) int64 {
		endpoint := &models.EndPoint{
			EUI: models.EUI{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x07, last}, Name: name, TenantID: tenantID,
			EPClass: "A", Tags: make(map[string]string),
			NwkSnKey: []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F, 0x10},
		}
		require.NoError(t, repo.Create(ctx, endpoint))
		if status != "" {
			changed, err := repo.TransitionEndpointStatus(ctx, tenantID, endpoint.ID, status)
			require.NoError(t, err)
			require.True(t, changed)
		}
		return endpoint.ID
	}
	ownAttached := create(updateStatusTestTenant, 0x30, "AcrossTenants-own-attached", updateStatusTestAttached)
	foreignAttached := create(deleteTestOtherTenant, 0x31, "AcrossTenants-foreign-attached", updateStatusTestAttached)
	foreignUnrecorded := create(deleteTestOtherTenant, 0x32, "AcrossTenants-foreign-unrecorded", updateStatusTestAttached)
	_, err := db.ExecContext(ctx, sqlForgetAttachmentChange, foreignUnrecorded)
	require.NoError(t, err)
	foreignNeverAttached := create(deleteTestOtherTenant, 0x33, "AcrossTenants-foreign-never-attached", "")
	decision, err := repo.GetByID(ctx, foreignAttached, deleteTestOtherTenant)
	require.NoError(t, err)
	require.NotNil(t, decision.AttachmentChangedAt, "a decision records its time")
	since := *decision.AttachmentChangedAt
	foreignDetachedLater := create(deleteTestOtherTenant, 0x34, "AcrossTenants-foreign-detached", updateStatusTestAttached)
	changed, err := repo.TransitionEndpointStatus(ctx, deleteTestOtherTenant, foreignDetachedLater, updateStatusTestDetached)
	require.NoError(t, err)
	require.True(t, changed)

	attached, err := repo.ListByStatus(ctx, updateStatusTestAttached, 0, listingPageSize)
	require.NoError(t, err)
	ids := endpointIDs(attached.Endpoints)
	assert.Subset(t, ids, []int64{ownAttached, foreignAttached, foreignUnrecorded}, "every tenant's attached endpoint")
	assert.NotContains(t, ids, foreignNeverAttached)
	assert.NotContains(t, ids, foreignDetachedLater)
	for _, endpoint := range attached.Endpoints {
		if endpoint.ID == foreignAttached {
			assert.Equal(t, deleteTestOtherTenant, endpoint.TenantID, "each endpoint keeps its own tenant")
			assert.Len(t, endpoint.NwkSnKey, 16, "the network key is decrypted for the attPrp")
			require.NotNil(t, endpoint.AttachmentChangedAt, "the page carries the decision the attPrp distributes")
			assert.True(t, since.Equal(*endpoint.AttachmentChangedAt))
		}
	}

	recorded, err := repo.ListAttachmentChangedSince(ctx, updateStatusTestAttached, nil, 0, listingPageSize)
	require.NoError(t, err)
	assert.Subset(t, endpointIDs(recorded.Endpoints), []int64{ownAttached, foreignAttached})
	assert.NotContains(t, endpointIDs(recorded.Endpoints), foreignUnrecorded, "only recorded changes have a time")

	detachedSince, err := repo.ListAttachmentChangedSince(ctx, updateStatusTestDetached, &since, 0, listingPageSize)
	require.NoError(t, err)
	assert.Contains(t, endpointIDs(detachedSince.Endpoints), foreignDetachedLater, "another tenant's detachment after the moment")
	attachedSince, err := repo.ListAttachmentChangedSince(ctx, updateStatusTestAttached, &since, 0, listingPageSize)
	require.NoError(t, err)
	assert.NotContains(t, endpointIDs(attachedSince.Endpoints), foreignAttached, "an attachment before the moment")

	ownOnly, err := repo.ListTenantByStatus(ctx, updateStatusTestTenant, updateStatusTestAttached, 0, listingPageSize)
	require.NoError(t, err)
	assert.Contains(t, endpointIDs(ownOnly.Endpoints), ownAttached, "a station not approved for the shared network is sent its own tenant's attachments")
	assert.NotContains(t, endpointIDs(ownOnly.Endpoints), foreignAttached, "and never another tenant's")
	assert.NotContains(t, endpointIDs(ownOnly.Endpoints), foreignUnrecorded)
	foreignOnly, err := repo.ListTenantByStatus(ctx, deleteTestOtherTenant, updateStatusTestAttached, 0, listingPageSize)
	require.NoError(t, err)
	assert.Subset(t, endpointIDs(foreignOnly.Endpoints), []int64{foreignAttached, foreignUnrecorded})
	assert.NotContains(t, endpointIDs(foreignOnly.Endpoints), ownAttached)

	ownRecorded, err := repo.ListTenantAttachmentChangedSince(ctx, updateStatusTestTenant, updateStatusTestAttached, nil, 0, listingPageSize)
	require.NoError(t, err)
	assert.Contains(t, endpointIDs(ownRecorded.Endpoints), ownAttached)
	assert.NotContains(t, endpointIDs(ownRecorded.Endpoints), foreignAttached)
	ownDetachedSince, err := repo.ListTenantAttachmentChangedSince(ctx, updateStatusTestTenant, updateStatusTestDetached, &since, 0, listingPageSize)
	require.NoError(t, err)
	assert.NotContains(t, endpointIDs(ownDetachedSince.Endpoints), foreignDetachedLater, "another tenant's detachment is not the station's")
	foreignDetachedSince, err := repo.ListTenantAttachmentChangedSince(ctx, deleteTestOtherTenant, updateStatusTestDetached, &since, 0, listingPageSize)
	require.NoError(t, err)
	assert.Contains(t, endpointIDs(foreignDetachedSince.Endpoints), foreignDetachedLater)
}

// One endpoint whose stored key or columns cannot be read is skipped, and the
// pages still move past it to every other tenant's attachment, including a
// page whose last row is the unreadable one.
func TestOneUnreadableKeyDoesNotStarveTheOtherTenants(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db := setupEndpointTestDB(t)
	defer func() { _ = db.Close() }() // #nosec G307 -- Test cleanup
	createTestTenant(t, db, updateStatusTestTenant, "TestTenant720")
	createTestTenant(t, db, deleteTestOtherTenant, "TestTenant721")
	cleanupEndpointTestData(t, db, "Unreadable%")
	defer cleanupEndpointTestData(t, db, "Unreadable%")
	repo := NewEndPointRepository(db, testsupport.TestCipher(), testutil.NewFakeClock(time.Date(2027, time.March, 1, 9, 0, 0, 0, time.UTC)), logger.Get())
	ctx := testutil.TestContext()
	create := func(tenantID int64, last byte) int64 {
		endpoint := &models.EndPoint{
			EUI: models.EUI{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x08, last}, Name: "Unreadable", TenantID: tenantID,
			EPClass: "A", Tags: make(map[string]string),
			NwkSnKey: []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F, 0x10},
		}
		require.NoError(t, repo.Create(ctx, endpoint))
		_, err := repo.TransitionEndpointStatus(ctx, tenantID, endpoint.ID, updateStatusTestAttached)
		require.NoError(t, err)
		return endpoint.ID
	}
	corrupt := create(deleteTestOtherTenant, 0x01)
	unscannable := create(deleteTestOtherTenant, 0x03)
	readable := create(updateStatusTestTenant, 0x02)
	_, err := db.ExecContext(ctx, `UPDATE endpoints SET nwk_key = '\xdeadbeefdeadbeefdeadbeefdeadbeef'::bytea WHERE id = $1`, corrupt)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE endpoints SET dual_chan = NULL WHERE id = $1`, unscannable)
	require.NoError(t, err)

	page, err := repo.ListByStatus(ctx, updateStatusTestAttached, unscannable-1, 1)
	require.NoError(t, err)
	assert.Empty(t, page.Endpoints)
	assert.Equal(t, unscannable, page.NextAfterID, "a page ending on a row that cannot be scanned still names where the next one starts")

	attached, err := repo.ListByStatus(ctx, updateStatusTestAttached, 0, listingPageSize)
	require.NoError(t, err)
	assert.Contains(t, endpointIDs(attached.Endpoints), readable)
	assert.NotContains(t, endpointIDs(attached.Endpoints), corrupt)

	var paged []int64
	afterID := corrupt - 1
	for {
		page, err := repo.ListByStatus(ctx, updateStatusTestAttached, afterID, 1)
		require.NoError(t, err)
		paged = append(paged, endpointIDs(page.Endpoints)...)
		if page.NextAfterID == 0 {
			break
		}
		afterID = page.NextAfterID
	}
	assert.Contains(t, paged, readable, "a page holding only the unreadable endpoint still moves on")
	assert.NotContains(t, paged, corrupt)
	assert.NotContains(t, paged, unscannable)
}

// Pages carry the fields an attach propagate sends and not the application key.
func TestAttachmentPagesCarryNoApplicationKey(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db := setupEndpointTestDB(t)
	defer func() { _ = db.Close() }() // #nosec G307 -- Test cleanup
	createTestTenant(t, db, updateStatusTestTenant, "TestTenant720")
	cleanupEndpointTestData(t, db, "Narrow%")
	defer cleanupEndpointTestData(t, db, "Narrow%")
	repo := NewEndPointRepository(db, testsupport.TestCipher(), testutil.NewFakeClock(time.Date(2027, time.March, 1, 9, 0, 0, 0, time.UTC)), logger.Get())
	ctx := testutil.TestContext()
	shAddr := uint16(0x1505)
	endpoint := &models.EndPoint{
		EUI: models.EUI{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x09, 0x01}, Name: "Narrow", TenantID: updateStatusTestTenant,
		EPClass: "A", Tags: make(map[string]string), ShAddr: &shAddr, Bidi: true, LastPacketCnt: 7, DualChan: true,
		NwkSnKey: []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F, 0x10},
		AppKey:   []byte{0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19, 0x1A, 0x1B, 0x1C, 0x1D, 0x1E, 0x1F, 0x20},
	}
	require.NoError(t, repo.Create(ctx, endpoint))
	_, err := repo.TransitionEndpointStatus(ctx, updateStatusTestTenant, endpoint.ID, updateStatusTestAttached)
	require.NoError(t, err)

	page, err := repo.ListByStatus(ctx, updateStatusTestAttached, endpoint.ID-1, 1)
	require.NoError(t, err)
	require.Len(t, page.Endpoints, 1)
	listed := page.Endpoints[0]
	assert.Equal(t, endpoint.ID, listed.ID)
	assert.Equal(t, endpoint.NwkSnKey, listed.NwkSnKey)
	assert.Equal(t, &shAddr, listed.ShAddr)
	assert.True(t, listed.Bidi)
	assert.True(t, listed.DualChan)
	assert.Equal(t, uint32(7), listed.LastPacketCnt)
	assert.Empty(t, listed.AppKey, "the application key is never read for a propagate")
	assert.Equal(t, endpoint.ID, page.NextAfterID, "a full page names where the next one starts")
}

const sqlPropagatedAt = `SELECT propagated_at FROM endpoints WHERE id = $1`

// sqlLastAttachedBsEui reads the station recorded on the endpoint.
const sqlLastAttachedBsEui = `SELECT last_attached_bs_eui FROM endpoints WHERE id = $1`

// Stations that complete the attach propagate in TestAttachmentStandsOnlyUntilALaterDecision.
const (
	standsOwnStation     uint64 = 0x70B3D59CD0000B01
	standsSecondStation  uint64 = 0x70B3D59CD0000B02
	standsFixedClockHour        = 9
)

// standsFixture is one endpoint whose attachment decisions the tests drive.
type standsFixture struct {
	t        *testing.T
	db       *sqlx.DB
	repo     *EndPointRepository
	endpoint *models.EndPoint
}

func newStandsFixture(t *testing.T, name string, last byte) *standsFixture {
	t.Helper()
	db := setupEndpointTestDB(t)
	t.Cleanup(func() { _ = db.Close() })
	createTestTenant(t, db, updateStatusTestTenant, "TestTenant720")
	createTestTenant(t, db, deleteTestOtherTenant, "TestTenant721")
	cleanupEndpointTestData(t, db, name+"%")
	t.Cleanup(func() { cleanupEndpointTestData(t, db, name+"%") })
	// The fixed process clock shows that decisions do not depend on it.
	repo := NewEndPointRepository(db, testsupport.TestCipher(), testutil.NewFakeClock(time.Date(2027, time.March, 1, standsFixedClockHour, 0, 0, 0, time.UTC)), logger.Get())
	endpoint := &models.EndPoint{
		EUI: models.EUI{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0A, last}, Name: name, TenantID: updateStatusTestTenant,
		EPClass: "A", Tags: make(map[string]string),
		NwkSnKey: []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F, 0x10},
	}
	require.NoError(t, repo.Create(testutil.TestContext(), endpoint))
	return &standsFixture{t: t, db: db, repo: repo, endpoint: endpoint}
}

// decide records a status decision and returns the decision time stored with it.
func (f *standsFixture) decide(status string) *time.Time {
	f.t.Helper()
	_, err := f.repo.RestateEndpointStatus(testutil.TestContext(), updateStatusTestTenant, f.endpoint.ID, status)
	require.NoError(f.t, err)
	stored, err := f.repo.GetByID(testutil.TestContext(), f.endpoint.ID, updateStatusTestTenant)
	require.NoError(f.t, err)
	require.NotNil(f.t, stored.AttachmentChangedAt)
	return stored.AttachmentChangedAt
}

func (f *standsFixture) attachmentStands(decidedAt *time.Time) bool {
	f.t.Helper()
	ok, err := f.repo.AttachmentStands(testutil.TestContext(), updateStatusTestTenant, f.endpoint.ID, decidedAt)
	require.NoError(f.t, err)
	return ok
}

func (f *standsFixture) detachmentStands(decidedAt *time.Time) bool {
	f.t.Helper()
	ok, err := f.repo.DetachmentStands(testutil.TestContext(), f.endpoint.EUI.ToUint64(), decidedAt)
	require.NoError(f.t, err)
	return ok
}

func (f *standsFixture) propagatedAt() *time.Time {
	f.t.Helper()
	var at *time.Time
	require.NoError(f.t, f.db.QueryRowxContext(testutil.TestContext(), sqlPropagatedAt, f.endpoint.ID).Scan(&at))
	return at
}

func (f *standsFixture) station() []byte {
	f.t.Helper()
	var eui []byte
	require.NoError(f.t, f.db.QueryRowxContext(testutil.TestContext(), sqlLastAttachedBsEui, f.endpoint.ID).Scan(&eui))
	return eui
}

// Decisions are timed on the database clock and strictly increase per
// endpoint, even when the process clock stands still.
func TestAttachmentDecisionsIncreaseOnTheDatabaseClock(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	f := newStandsFixture(t, "DecisionClock", 0x02)
	first := f.decide(updateStatusTestAttached)
	second := f.decide(updateStatusTestAttached)
	third := f.decide(updateStatusTestDetached)
	assert.True(t, second.After(*first), "a restated decision is a newer one")
	assert.True(t, third.After(*second))
	assert.False(t, first.Equal(time.Date(2027, time.March, 1, standsFixedClockHour, 0, 0, 0, time.UTC)), "the process clock is not the decision time")
}

// An attach propagate is sent only while exactly the decision it carries
// stands; its completion records that decision as propagated, and names the
// station its downlinks wait at only when the station is the owner's.
func TestAttachmentStandsOnlyUntilALaterDecision(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	f := newStandsFixture(t, "Stands", 0x01)
	ctx := testutil.TestContext()
	attached := f.decide(updateStatusTestAttached)

	assert.True(t, f.attachmentStands(attached), "the attachment as decided")
	earlier := attached.Add(-time.Microsecond)
	assert.False(t, f.attachmentStands(&earlier), "an older decision")
	ok, err := f.repo.AttachmentStands(ctx, deleteTestOtherTenant, f.endpoint.ID, attached)
	require.NoError(t, err)
	assert.False(t, ok, "another tenant does not hold the endpoint")

	require.NoError(t, f.repo.MarkAttachmentPropagated(ctx, updateStatusTestTenant, f.endpoint.ID, attached, nil))
	require.NotNil(t, f.propagatedAt())
	assert.True(t, f.propagatedAt().Equal(*attached), "propagated as of the decision it carried")
	assert.Nil(t, f.station(), "a foreign completer never becomes the serving station")
	own := standsOwnStation
	require.NoError(t, f.repo.MarkAttachmentPropagated(ctx, updateStatusTestTenant, f.endpoint.ID, attached, &own))
	assert.Equal(t, mioty.EUI64Bytes(standsOwnStation), f.station(), "an owner station serves the unheard endpoint")
	second := standsSecondStation
	require.NoError(t, f.repo.MarkAttachmentPropagated(ctx, updateStatusTestTenant, f.endpoint.ID, attached, &second))
	assert.Equal(t, mioty.EUI64Bytes(standsOwnStation), f.station(), "a later completion keeps the recorded station")

	detached := f.decide(updateStatusTestDetached)
	assert.False(t, f.attachmentStands(attached), "a detachment supersedes the attachment")
	require.NoError(t, f.repo.MarkAttachmentPropagated(ctx, updateStatusTestTenant, f.endpoint.ID, detached, nil))
	assert.True(t, f.propagatedAt().Equal(*attached), "a detached endpoint is not marked propagated")

	reattached := f.decide(updateStatusTestAttached)
	assert.False(t, f.attachmentStands(attached), "a reattachment is a newer decision")
	assert.True(t, f.attachmentStands(reattached))
	require.NoError(t, f.repo.MarkAttachmentPropagated(ctx, updateStatusTestTenant, f.endpoint.ID, attached, nil))
	assert.True(t, f.propagatedAt().Equal(*attached), "a completion of a superseded attachment records nothing")
}

// A detach propagate is sent only while no attachment of the EUI was decided
// after it: a detach followed by a reattach, a reconcile that read the
// detachment before a reattach, and an EUI registered again after delete.
func TestDetachmentStandsOnlyWhileNotReattached(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	f := newStandsFixture(t, "DetStands", 0x03)
	ctx := testutil.TestContext()
	f.decide(updateStatusTestAttached)
	detached := f.decide(updateStatusTestDetached)
	assert.True(t, f.detachmentStands(detached), "the detachment as decided")
	assert.True(t, f.detachmentStands(nil), "no endpoint with the EUI is attached")

	reattached := f.decide(updateStatusTestAttached)
	assert.False(t, f.detachmentStands(detached), "a reattachment after the detachment")
	assert.False(t, f.detachmentStands(nil), "an EUI-only detach while the EUI is attached")
	assert.True(t, f.detachmentStands(reattached), "a detach decided no earlier than the attachment, such as a deregistration")

	_, err := f.repo.DeleteByTenant(ctx, updateStatusTestTenant, f.endpoint.EUI[:])
	require.NoError(t, err)
	assert.True(t, f.detachmentStands(nil), "the deleted EUI is attached nowhere")
	again := &models.EndPoint{
		EUI: f.endpoint.EUI, Name: "DetStands-again", TenantID: deleteTestOtherTenant,
		EPClass: "A", Tags: make(map[string]string), NwkSnKey: f.endpoint.NwkSnKey,
	}
	require.NoError(t, f.repo.Create(ctx, again))
	_, err = f.repo.RestateEndpointStatus(ctx, deleteTestOtherTenant, again.ID, updateStatusTestAttached)
	require.NoError(t, err)
	assert.False(t, f.detachmentStands(nil), "the EUI registered again by another tenant and attached")
	assert.False(t, f.detachmentStands(detached), "an old detachment of the deleted endpoint")
}

// The preferred station of a UL data transmit is only a station of the
// endpoint's own tenant.
func TestPreferredStationIsOnlyTheOwnersStation(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	f := newStandsFixture(t, "Preferred", 0x04)
	ctx := testutil.TestContext()
	createTestBaseStation(t, f.db, 9401, standsOwnStation, updateStatusTestTenant, "Preferred-own")
	createTestBaseStation(t, f.db, 9402, standsSecondStation, deleteTestOtherTenant, "Preferred-foreign")
	t.Cleanup(func() {
		_, _ = f.db.ExecContext(ctx, `DELETE FROM basestations WHERE id IN (9401, 9402)`)
	})
	setStation := func(eui uint64) {
		_, err := f.db.ExecContext(ctx, `UPDATE endpoints SET last_attached_bs_eui = $2 WHERE id = $1`, f.endpoint.ID, mioty.EUI64Bytes(eui))
		require.NoError(t, err)
	}

	setStation(standsSecondStation)
	preferred, found, err := f.repo.GetPreferredBsEui(ctx, updateStatusTestTenant, f.endpoint.EUI[:])
	require.NoError(t, err)
	assert.False(t, found, "a foreign station that heard the endpoint is not preferred")
	assert.Nil(t, preferred)

	setStation(standsOwnStation)
	preferred, found, err = f.repo.GetPreferredBsEui(ctx, updateStatusTestTenant, f.endpoint.EUI[:])
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, standsOwnStation, *preferred)
}
