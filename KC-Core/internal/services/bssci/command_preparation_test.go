package bssciservices

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/testdevice"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/applayer"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/scheduler"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

var (
	preparationAppKey = []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	preparationEUI    = models.EUI{0x70, 0xB3, 0xD5, 0x67, 0x70, 0, 0, 1}
)

const (
	preparationRxTime   = int64(1_700_000_000_000_000_000)
	preparationTenant   = int64(7)
	preparationStation  = uint64(0xAA)
	preparationReadID   = "reading-1"
	preparationReadCnt  = int64(41)
	preparationDownData = 5
)

type fakePreparationTx struct {
	stationUnconfirmed bool
	endpoint           *models.EndPoint
	downlink           *storage.DownlinkMessage
	source             *models.CommandSource
	reading            *models.ReadingFacts
	counterErr         error
	nextNumber         uint32
	definition         *models.Blueprint
	definitionErr      error
	lockedEndpoint     *models.EndPoint
	overTheAir         bool
	forwardKey         *models.ApplicationSessionKey
	sessionErr         error

	// behind are the commands queued after downlink.
	behind       []*storage.DownlinkMessage
	holds        []models.HoldReason
	reserved     bool
	inserted     *models.DownlinkAttempt
	newKeyNeeded bool
	numbersSpent int
}

func (f *fakePreparationTx) LockEndpoint(context.Context, int64, []byte) (*models.EndPoint, error) {
	if f.lockedEndpoint != nil {
		return f.lockedEndpoint, nil
	}
	return f.endpoint, nil
}

func (f *fakePreparationTx) PendingDownlinks(_ context.Context, _ int64, _ []byte, limit int) ([]*storage.DownlinkMessage, error) {
	if f.downlink == nil || f.reserved {
		return nil, storage.ErrNotFound
	}
	queue := append([]*storage.DownlinkMessage{f.downlink}, f.behind...)
	return queue[:min(limit, len(queue))], nil
}

func (f *fakePreparationTx) ReserveDownlink(context.Context, *storage.DownlinkMessage, int64, uint64) error {
	f.reserved = true
	return nil
}

func (f *fakePreparationTx) HoldDownlink(_ context.Context, _, _ int64, reason models.HoldReason) error {
	f.holds = append(f.holds, reason)
	return nil
}

func (f *fakePreparationTx) HasActiveSession(context.Context, int64) (bool, error) {
	return f.overTheAir, f.sessionErr
}

func (f *fakePreparationTx) ForwardKey(context.Context, int64, int64) (*models.ApplicationSessionKey, error) {
	return f.forwardKey, nil
}

func (f *fakePreparationTx) StationHoldsEndpoint(context.Context, int64, int64) (bool, error) {
	return !f.stationUnconfirmed, nil
}

func (f *fakePreparationTx) CommandSource(context.Context, int64, int64, models.KeyFingerprint) (*models.CommandSource, error) {
	return f.source, nil
}

func (f *fakePreparationTx) ReserveApplicationCounter(context.Context, models.KeyFingerprint) (uint32, error) {
	if f.counterErr != nil {
		return 0, f.counterErr
	}
	f.numbersSpent++
	return f.nextNumber, nil
}

func (f *fakePreparationTx) RequireNewKey(context.Context, int64, int64) error {
	f.newKeyNeeded = true
	return nil
}

func (f *fakePreparationTx) Reading(context.Context, int64, string) (*models.ReadingFacts, error) {
	if f.reading == nil {
		return nil, storage.ErrNotFound
	}
	return f.reading, nil
}

func (f *fakePreparationTx) InsertAttempt(_ context.Context, attempt *models.DownlinkAttempt) error {
	f.inserted = attempt
	return nil
}

type fakePreparationRunner struct{ tx *fakePreparationTx }

type fakeCommandEndpoints struct{ tx *fakePreparationTx }

func (f fakeCommandEndpoints) GetByEUI(context.Context, int64, []byte) (*models.EndPoint, error) {
	known := *f.tx.endpoint
	return &known, nil
}

type fakeCommandDefinitions struct {
	definition *models.Blueprint
	err        error
}

func (f fakeCommandDefinitions) ResolveForReading(context.Context, int64, *models.EndPoint) (*models.Blueprint, error) {
	return f.definition, f.err
}

func (r fakePreparationRunner) Run(_ context.Context, fn func(CommandPreparationTx) error) error {
	return fn(r.tx)
}

const (
	testTransport        = 300 * time.Millisecond
	testLead             = 200 * time.Millisecond
	testClockUncertainty = 50 * time.Millisecond
	noData               = 0
)

var testWindowTiming = WindowTiming{Transport: testTransport, Lead: testLead, MaxSampleAge: time.Minute}

func definitionOf(t *testing.T, crypto string, formatID int) *models.Blueprint {
	t.Helper()
	spec := map[string]any{"downlink": []map[string]any{{"id": formatID, "crypto": crypto}}}
	specJSON, err := json.Marshal(spec)
	require.NoError(t, err)
	return &models.Blueprint{SpecJSON: specJSON}
}

func newPreparationTx(t *testing.T, crypto string, dataLen int) *fakePreparationTx {
	t.Helper()
	deliver := models.UnprotectedDeliver
	return &fakePreparationTx{
		endpoint: &models.EndPoint{
			ID: 3, TenantID: preparationTenant, EUI: preparationEUI, AppKey: preparationAppKey, SetupNumber: 1,
			RulesStatus: models.RulesActive, ApplicationKeyStatus: models.ApplicationKeyReady,
			UnprotectedPolicy: &deliver,
		},
		definition: definitionOf(t, crypto, 1),
		downlink: &storage.DownlinkMessage{
			ID: 9, QueID: 11, Format: 1, Payload: make([]byte, dataLen), SourceType: string(models.SourceKiloCenter),
		},
		reading: &models.ReadingFacts{SetupNumber: 1, PacketCnt: preparationReadCnt, RxTime: preparationRxTime, Mode: "ulp"},
	}
}

func windowInputs(now time.Time, sample scheduler.ClockSample, timing WindowTiming) scheduler.WindowInputs {
	return scheduler.WindowInputs{
		RxTime: preparationRxTime, Mode: "ulp", Sample: sample, Now: now,
		Transport: timing.Transport, Lead: timing.Lead, MaxSampleAge: timing.MaxSampleAge,
	}
}

type preparedAt struct {
	prepared *PreparedCommand
	tx       *fakePreparationTx
}

func prepareWith(t *testing.T, tx *fakePreparationTx, now time.Time, sample *scheduler.ClockSample, readingID string) preparedAt {
	t.Helper()
	timing := testWindowTiming
	preparer, err := NewCommandPreparer(fakeCommandEndpoints{tx}, fakeCommandDefinitions{definition: tx.definition, err: tx.definitionErr}, fakePreparationRunner{tx}, timing, func() time.Time { return now })
	require.NoError(t, err)
	prepared, err := preparer.Prepare(testutil.TestContext(), PrepareRequest{
		TenantID: preparationTenant, EpEUI: preparationEUI.ToUint64(), StationID: preparationStation, ReadingID: readingID, Clock: sample,
	})
	require.NoError(t, err)
	return preparedAt{prepared: prepared, tx: tx}
}

func prepareFailing(t *testing.T, tx *fakePreparationTx, now time.Time) error {
	t.Helper()
	timing := testWindowTiming
	preparer, err := NewCommandPreparer(fakeCommandEndpoints{tx}, fakeCommandDefinitions{definition: tx.definition, err: tx.definitionErr}, fakePreparationRunner{tx}, timing,
		func() time.Time { return now })
	require.NoError(t, err)
	_, err = preparer.Prepare(testutil.TestContext(), PrepareRequest{
		TenantID: preparationTenant, EpEUI: preparationEUI.ToUint64(), StationID: preparationStation, ReadingID: preparationReadID, Clock: freshSample(now),
	})
	return err
}

func freshSample(now time.Time) *scheduler.ClockSample {
	return &scheduler.ClockSample{Offset: 0, Uncertainty: testClockUncertainty, TakenAt: now.Add(-time.Second)}
}

// sampleAt is a sample taken at the moment of the check, so the station clock's drift adds nothing to the limit.
func sampleAt(at time.Time) *scheduler.ClockSample {
	return &scheduler.ClockSample{Offset: 0, Uncertainty: testClockUncertainty, TakenAt: at}
}

func latestHandoverFor(t *testing.T, at time.Time) time.Time {
	t.Helper()
	timing := testWindowTiming
	latest, err := scheduler.LatestHandover(windowInputs(at, *sampleAt(at), timing))
	require.NoError(t, err)
	return latest
}

func TestPrepare_NetworkCounterCommandIsOpenedByTheDeviceUnderTheReadingsNumber(t *testing.T) {
	tx := newPreparationTx(t, "0x11", preparationDownData)
	tx.downlink.Payload = []byte{1, 2, 3, 4, 5}
	now := time.Unix(0, preparationRxTime).Add(time.Second)
	got := prepareWith(t, tx, now, freshSample(now), preparationReadID)

	require.NotNil(t, got.prepared)
	require.NotNil(t, got.prepared.Attempt.Counter)
	assert.Equal(t, preparationReadCnt, *got.prepared.Attempt.Counter)
	opened, err := testdevice.New(preparationEUI.ToUint64(), preparationAppKey).OpenDownlink(0x11, uint32(preparationReadCnt), got.prepared.Attempt.Payload)
	require.NoError(t, err)
	assert.Equal(t, []byte{1, 2, 3, 4, 5}, opened)
	assert.True(t, tx.reserved)
	assert.Equal(t, got.prepared.Attempt, tx.inserted)
	assert.NotNil(t, got.prepared.Attempt.LatestHandoverAt)
}

func TestPrepare_TheHandoverLimitItselfStillPassesAndOneNanosecondLaterWaits(t *testing.T) {
	anchor := time.Unix(0, preparationRxTime).Add(time.Second)
	latest := latestHandoverFor(t, anchor)

	atLimit := prepareWith(t, newPreparationTx(t, "0x11", preparationDownData), latest, sampleAt(latest), preparationReadID)
	require.NotNil(t, atLimit.prepared, "the moment at the limit passes")

	lateAt := latest.Add(time.Nanosecond)
	late := prepareWith(t, newPreparationTx(t, "0x11", preparationDownData), lateAt, sampleAt(lateAt), preparationReadID)
	assert.Nil(t, late.prepared)
	assert.False(t, late.tx.reserved, "a missed window reserves nothing and spends no number")
	assert.Empty(t, late.tx.holds, "no reason is recorded for a window that is simply gone")
}

func TestPrepare_WithoutAClockSampleTheWindowIsNotProvableAndTheCommandSaysSo(t *testing.T) {
	now := time.Unix(0, preparationRxTime).Add(time.Second)
	got := prepareWith(t, newPreparationTx(t, "0x11", preparationDownData), now, nil, preparationReadID)
	assert.Nil(t, got.prepared)
	assert.Equal(t, []models.HoldReason{models.HoldWindowNotProvable}, got.tx.holds)
}

func TestPrepare_ANewJoinSinceTheReadingMakesTheWindowStale(t *testing.T) {
	tx := newPreparationTx(t, "0x11", preparationDownData)
	tx.endpoint.SessionNumber = 1
	now := time.Unix(0, preparationRxTime).Add(time.Second)
	got := prepareWith(t, tx, now, freshSample(now), preparationReadID)
	assert.Nil(t, got.prepared)
	assert.False(t, tx.reserved)
}

func TestPrepare_ProtectedSizesAtAndOverTheLimit(t *testing.T) {
	now := time.Unix(0, preparationRxTime).Add(time.Second)
	for _, tc := range []struct {
		crypto string
		limit  int
	}{{"0x11", 196}, {"0x41", 193}} {
		fits := prepareWith(t, newPreparationTx(t, tc.crypto, tc.limit), now, freshSample(now), preparationReadID)
		require.NotNil(t, fits.prepared, tc.crypto)
		assert.Len(t, fits.prepared.Attempt.Payload, 200, tc.crypto)

		over := prepareWith(t, newPreparationTx(t, tc.crypto, tc.limit+1), now, freshSample(now), preparationReadID)
		assert.Nil(t, over.prepared, tc.crypto)
		assert.Equal(t, []models.HoldReason{models.HoldSizeExceeded}, over.tx.holds, tc.crypto)
	}
}

func TestPrepare_ApplicationCounterCommandNeedsNoWindowAndIsOpenedByTheDevice(t *testing.T) {
	tx := newPreparationTx(t, "0x41", preparationDownData)
	tx.downlink.Payload = []byte{9, 8, 7}
	tx.nextNumber = 5
	got := prepareWith(t, tx, time.Unix(0, preparationRxTime), nil, "")

	require.NotNil(t, got.prepared)
	assert.Equal(t, int64(5), *got.prepared.Attempt.Counter)
	opened, err := testdevice.New(preparationEUI.ToUint64(), preparationAppKey).OpenDownlink(0x41, 0, got.prepared.Attempt.Payload)
	require.NoError(t, err)
	assert.Equal(t, []byte{9, 8, 7}, opened)
	assert.False(t, got.prepared.cntDepend(), "an application counter needs no telegram of its own number")
}

func TestPrepare_ACounterThatCannotBeProvenOrIsUsedUpHoldsTheCommand(t *testing.T) {
	now := time.Unix(0, preparationRxTime)
	unproven := newPreparationTx(t, "0x41", preparationDownData)
	unproven.counterErr = storage.ErrCounterUnproven
	got := prepareWith(t, unproven, now, nil, "")
	assert.Nil(t, got.prepared)
	assert.Equal(t, []models.HoldReason{models.HoldCounterUnproven}, unproven.holds)
	assert.False(t, unproven.reserved)

	exhausted := newPreparationTx(t, "0x41", preparationDownData)
	exhausted.counterErr = storage.ErrCounterExhausted
	got = prepareWith(t, exhausted, now, nil, "")
	assert.Nil(t, got.prepared)
	assert.Equal(t, []models.HoldReason{models.HoldNeedsNewKey}, exhausted.holds)
	assert.True(t, exhausted.newKeyNeeded)
}

func TestPrepare_CommandsWithoutADefinitionOrFormatOrOfAnApplicationCenterAreHeldWithAReason(t *testing.T) {
	now := time.Unix(0, preparationRxTime).Add(time.Second)

	noDefinition := newPreparationTx(t, "0x11", preparationDownData)
	noDefinition.definition = nil
	assert.Equal(t, []models.HoldReason{models.HoldNoDefinition}, prepareWith(t, noDefinition, now, freshSample(now), preparationReadID).tx.holds)

	unknownFormat := newPreparationTx(t, "0x11", preparationDownData)
	unknownFormat.downlink.Format = 4
	assert.Equal(t, []models.HoldReason{models.HoldUnknownFormat}, prepareWith(t, unknownFormat, now, freshSample(now), preparationReadID).tx.holds)

	fromCenter := newPreparationTx(t, "0x11", preparationDownData)
	fromCenter.downlink.SourceType = string(models.SourceApplicationCenter)
	fromCenter.source = &models.CommandSource{Type: models.SourceApplicationCenter}
	got := prepareWith(t, fromCenter, now, freshSample(now), preparationReadID)
	assert.Nil(t, got.prepared, "data from an application center cannot be proven protected")
	assert.Equal(t, []models.HoldReason{models.HoldSourceUnverified}, fromCenter.holds)

	changed := newPreparationTx(t, "0x11", preparationDownData)
	changed.source = &models.CommandSource{Type: models.SourceKiloCenter, Revision: 2}
	assert.Equal(t, []models.HoldReason{models.HoldSourceChanged}, prepareWith(t, changed, now, freshSample(now), preparationReadID).tx.holds)
}

func TestPrepare_AMissingFormatIdReadsAsFormatZero(t *testing.T) {
	tx := newPreparationTx(t, "0x41", preparationDownData)
	specJSON, _ := json.Marshal(map[string]any{"downlink": []map[string]any{{"crypto": "0x41"}}})
	tx.definition = &models.Blueprint{SpecJSON: specJSON}
	tx.downlink.Format = 0
	got := prepareWith(t, tx, time.Unix(0, preparationRxTime), nil, "")
	assert.NotNil(t, got.prepared)
}

func TestPrepare_APreviousRulesEndpointIsLeftAlone(t *testing.T) {
	tx := newPreparationTx(t, "0x41", preparationDownData)
	tx.endpoint.RulesStatus = models.RulesPrevious
	got := prepareWith(t, tx, time.Unix(0, preparationRxTime), nil, "")
	assert.Nil(t, got.prepared)
	assert.False(t, tx.reserved)
}

func TestPrepare_ADefinitionFromTheCatalogIsUsedLikeTheOneOfTheReadings(t *testing.T) {
	tx := newPreparationTx(t, "0x41", preparationDownData)
	tx.endpoint.BlueprintSnapshot = nil
	got := prepareWith(t, tx, time.Unix(0, preparationRxTime), nil, "")
	assert.NotNil(t, got.prepared)
	assert.Equal(t, []models.HoldReason{""}, tx.holds, "no reason is set; the clear is recorded")
}

func TestPrepare_ADefinitionThatCannotBeReadIsAnErrorAndNotAMissingDefinition(t *testing.T) {
	tx := newPreparationTx(t, "0x41", preparationDownData)
	tx.definitionErr = errors.New("catalog down")
	require.Error(t, prepareFailing(t, tx, time.Unix(0, preparationRxTime)))
	assert.Empty(t, tx.holds)
	assert.False(t, tx.reserved)
}

func TestPrepare_AFailedReadOfTheKeyIsAnErrorAndNotAKeyThatIsNotReady(t *testing.T) {
	tx := newPreparationTx(t, "0x41", preparationDownData)
	tx.sessionErr = errors.New("database down")
	require.Error(t, prepareFailing(t, tx, time.Unix(0, preparationRxTime)))
	assert.Empty(t, tx.holds)
	assert.False(t, tx.reserved)
}

func TestPrepare_ASetupChangedSinceTheDefinitionWasReadWaitsForTheNextWindow(t *testing.T) {
	tx := newPreparationTx(t, "0x41", preparationDownData)
	locked := *tx.endpoint
	locked.SetupNumber = tx.endpoint.SetupNumber + 1
	tx.lockedEndpoint = &locked
	got := prepareWith(t, tx, time.Unix(0, preparationRxTime), nil, "")
	assert.Nil(t, got.prepared)
	assert.False(t, tx.reserved)
}

func TestPrepare_AForwardSecretModeWithoutAnAttachmentIsHeldAsAKeyNotReady(t *testing.T) {
	tx := newPreparationTx(t, "0x51", preparationDownData)
	got := prepareWith(t, tx, time.Unix(0, preparationRxTime), nil, "")
	assert.Nil(t, got.prepared)
	assert.Equal(t, []models.HoldReason{models.HoldKeyNotReady}, tx.holds)
}

// rollingDevice is a device that joined once over the air under forward secrecy, with its independent counterpart.
func rollingDevice(t *testing.T, crypto string) (*fakePreparationTx, *testdevice.Device) {
	t.Helper()
	device := testdevice.New(preparationEUI.ToUint64(), preparationAppKey)
	nonce := device.AttachmentNonce(1)
	sign := []byte{9, 9, 9, 9}
	device.Attach(1, sign, true)
	tx := newPreparationTx(t, crypto, preparationDownData)
	attachCnt := uint32(1)
	tx.endpoint.Nonce, tx.endpoint.Sign, tx.endpoint.AttachCnt = nonce, sign, &attachCnt
	tx.downlink.Payload = []byte{4, 5, 6}
	tx.overTheAir = true
	tx.nextNumber = 7
	return tx, device
}

func TestPrepare_ARollingDeviceKeepsItsSourceAndCounterAfterItsKeyIsErased(t *testing.T) {
	for _, mode := range []byte{0x31, 0x51} {
		crypto := map[byte]string{0x31: "0x31", 0x51: "0x51"}[mode]
		now := time.Unix(0, preparationRxTime).Add(time.Second)

		before, _ := rollingDevice(t, crypto)
		first := prepareWith(t, before, now, freshSample(now), preparationReadID)
		require.NotNil(t, first.prepared, crypto)

		erased, device := rollingDevice(t, crypto)
		erased.endpoint.AppKey = nil
		erased.forwardKey = &models.ApplicationSessionKey{
			AppKeyCheck: applayer.KeyCheckValue(preparationAppKey), AttachCnt: 1, SessionKey: device.SessionKey(),
		}
		second := prepareWith(t, erased, now, freshSample(now), preparationReadID)
		require.NotNil(t, second.prepared, crypto)

		assert.Equal(t, first.prepared.Attempt.KeyFingerprint, second.prepared.Attempt.KeyFingerprint, crypto)
		var counter uint32
		if mode == 0x31 {
			counter = uint32(preparationReadCnt)
		} else {
			assert.Equal(t, int64(7), *second.prepared.Attempt.Counter, crypto)
		}
		opened, err := device.OpenDownlink(mode, counter, second.prepared.Attempt.Payload)
		require.NoError(t, err, crypto)
		assert.Equal(t, []byte{4, 5, 6}, opened, crypto)
	}
}

func TestPrepare_AnErasedKeyWithoutARecordedChainHoldsTheCommand(t *testing.T) {
	tx, _ := rollingDevice(t, "0x31")
	tx.endpoint.AppKey = nil
	now := time.Unix(0, preparationRxTime).Add(time.Second)
	got := prepareWith(t, tx, now, freshSample(now), preparationReadID)
	assert.Nil(t, got.prepared)
	assert.Equal(t, []models.HoldReason{models.HoldKeyNotReady}, tx.holds)
}

func TestPrepare_AnAcknowledgmentWithoutDataNeedsNoDefinitionSourceOrNumber(t *testing.T) {
	tx := newPreparationTx(t, "0x41", noData)
	tx.definition = nil
	tx.downlink.Payload = nil
	tx.downlink.SourceType = string(models.SourceApplicationCenter)
	got := prepareWith(t, tx, time.Unix(0, preparationRxTime), nil, "")

	require.NotNil(t, got.prepared)
	assert.Empty(t, got.prepared.Attempt.Payload)
	assert.Equal(t, int(blueprint.CryptoModeNone), got.prepared.Attempt.CryptoMode)
	assert.Nil(t, got.prepared.Attempt.Counter)
	assert.False(t, got.prepared.cntDepend())
}

func TestPrepare_DataBoundToPacketNumbersChosenOutsideIsHeldAndNeverSealed(t *testing.T) {
	now := time.Unix(0, preparationRxTime).Add(time.Second)
	tx := newPreparationTx(t, "0x11", preparationDownData)
	tx.downlink.CntDepend = true
	tx.downlink.PacketCntArray = []int64{42}
	got := prepareWith(t, tx, now, freshSample(now), preparationReadID)
	assert.Nil(t, got.prepared)
	assert.Equal(t, []models.HoldReason{models.HoldCounterBound}, tx.holds)
}

func TestPrepare_AnEncryptedModeWithoutASignatureIsHeldAndNeverSentPlain(t *testing.T) {
	now := time.Unix(0, preparationRxTime).Add(time.Second)
	for _, crypto := range []string{"0x01", "0x21"} {
		tx := newPreparationTx(t, crypto, preparationDownData)
		got := prepareWith(t, tx, now, freshSample(now), preparationReadID)
		assert.Nil(t, got.prepared, crypto)
		assert.Equal(t, []models.HoldReason{models.HoldInvalidMode}, tx.holds, crypto)
	}
}

func TestPrepare_ACommandWaitsVisiblyUntilTheStationConfirmedTheEndpoint(t *testing.T) {
	now := time.Unix(0, preparationRxTime).Add(time.Second)
	tx := newPreparationTx(t, "0x11", preparationDownData)
	tx.stationUnconfirmed = true
	got := prepareWith(t, tx, now, freshSample(now), preparationReadID)
	assert.Nil(t, got.prepared)
	assert.False(t, tx.reserved)
	assert.Equal(t, []models.HoldReason{models.HoldStationUnclear}, tx.holds)
}

func commandBehind(queID int64) *storage.DownlinkMessage {
	return &storage.DownlinkMessage{ID: queID - 2, QueID: queID, Format: 1, Payload: []byte{1}, SourceType: string(models.SourceKiloCenter)}
}

func TestPrepare_ACommandWithAReasonOfItsOwnDoesNotStopTheOnesBehindIt(t *testing.T) {
	tx := newPreparationTx(t, "0x41", preparationDownData)
	tx.downlink.Format = 4
	tx.behind = []*storage.DownlinkMessage{commandBehind(12)}

	got := prepareWith(t, tx, time.Unix(0, preparationRxTime), nil, "")

	require.NotNil(t, got.prepared)
	assert.Equal(t, int64(12), got.prepared.Downlink.QueID, "the command behind goes out")
	assert.Equal(t, []models.HoldReason{models.HoldUnknownFormat}, tx.holds[:1], "the one passed over names its reason")
}

func TestPrepare_AReasonThatHoldsTheWholeEndpointEndsTheSearch(t *testing.T) {
	tx := newPreparationTx(t, "0x41", preparationDownData)
	tx.counterErr = storage.ErrCounterUnproven
	tx.behind = []*storage.DownlinkMessage{commandBehind(12)}

	got := prepareWith(t, tx, time.Unix(0, preparationRxTime), nil, "")

	assert.Nil(t, got.prepared)
	assert.Equal(t, []models.HoldReason{models.HoldCounterUnproven}, tx.holds, "the commands behind are not tried")
}

func TestPrepare_SendableCommandsKeepTheirQueueOrder(t *testing.T) {
	tx := newPreparationTx(t, "0x41", preparationDownData)
	tx.downlink.Payload = []byte{9}
	tx.behind = []*storage.DownlinkMessage{commandBehind(12)}

	got := prepareWith(t, tx, time.Unix(0, preparationRxTime), nil, "")

	require.NotNil(t, got.prepared)
	assert.Equal(t, int64(11), got.prepared.Downlink.QueID)
}

func TestPrepare_OnlyTheFirstCommandsOfTheQueueAreLookedAt(t *testing.T) {
	tx := newPreparationTx(t, "0x41", preparationDownData)
	tx.downlink.Format = 4
	for i := range commandSearchDepth {
		behind := commandBehind(int64(12 + i))
		behind.Format = 4
		tx.behind = append(tx.behind, behind)
	}
	tx.behind = append(tx.behind, commandBehind(100))

	got := prepareWith(t, tx, time.Unix(0, preparationRxTime), nil, "")

	assert.Nil(t, got.prepared, "a sendable command beyond the search depth is not reached")
	assert.Len(t, tx.holds, commandSearchDepth)
}
