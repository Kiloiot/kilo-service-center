package bssciservices

import (
	"bytes"
	"context"
	"encoding/hex"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/applayer"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	intakeSignedLimit   = 196
	intakeAgnosticLimit = 193
	intakeCenterEUI     = uint64(0x70b3d59cd0000001)
	intakeRevision      = int64(2)
)

type intakeChain struct{ reached *models.ApplicationSessionKey }

func (c intakeChain) Get(context.Context, int64, int64) (*models.ApplicationSessionKey, error) {
	if c.reached == nil {
		return nil, storage.ErrNotFound
	}
	return c.reached, nil
}

type intakeSources struct{ decided *models.CommandSource }

func (s intakeSources) Get(context.Context, int64, int64, models.KeyFingerprint) (*models.CommandSource, error) {
	if s.decided == nil {
		return nil, storage.ErrNotFound
	}
	return s.decided, nil
}

func intakeFor(t *testing.T, tx *fakePreparationTx, decided *models.CommandSource) *CommandIntake {
	t.Helper()
	intake, err := NewCommandIntake(fakeCommandEndpoints{tx}, fakeCommandDefinitions{definition: tx.definition}, intakeSources{decided: decided}, intakeChain{reached: tx.forwardKey})
	require.NoError(t, err)
	return intake
}

func queuedCommand(dataLen int, center bool) *storage.DownlinkMessage {
	dl := &storage.DownlinkMessage{
		TenantID: strconv.FormatInt(preparationTenant, 10), EPEUI: hex.EncodeToString(preparationEUI[:]), Format: 1,
		Payload: make([]byte, dataLen),
	}
	if center {
		eui := intakeCenterEUI
		dl.ACEUI = &eui
	}
	return dl
}

func TestAdmit_NamesWhoProtectsTheCommandAndTheRevisionInForce(t *testing.T) {
	own := &models.CommandSource{Type: models.SourceKiloCenter, Revision: intakeRevision}
	center := &models.CommandSource{Type: models.SourceApplicationCenter, ACEUI: mioty.EUI64Bytes(intakeCenterEUI), Revision: intakeRevision}
	other := &models.CommandSource{Type: models.SourceApplicationCenter, ACEUI: mioty.EUI64Bytes(intakeCenterEUI + 1), Revision: intakeRevision}
	cases := []struct {
		name     string
		center   bool
		decided  *models.CommandSource
		wantType models.SourceType
		wantRev  *int64
	}{
		{"page command, nothing decided", false, nil, models.SourceKiloCenter, nil},
		{"center command, nothing decided", true, nil, models.SourceApplicationCenter, nil},
		{"center command, decided for the center", true, center, models.SourceApplicationCenter, &center.Revision},
		{"center command, decided for another center", true, other, models.SourceApplicationCenter, nil},
		{"center command, decided for KiloCenter", true, own, models.SourceKiloCenter, &own.Revision},
		{"page command, decided for KiloCenter", false, own, models.SourceKiloCenter, &own.Revision},
		{"page command, decided for the center", false, center, models.SourceKiloCenter, &center.Revision},
	}
	for _, tc := range cases {
		dl := queuedCommand(1, tc.center)
		require.NoError(t, intakeFor(t, newPreparationTx(t, "0x11", 1), tc.decided).Admit(testutil.TestContext(), dl), tc.name)
		assert.Equal(t, string(tc.wantType), dl.SourceType, tc.name)
		assert.Equal(t, tc.wantRev, dl.SourceRevision, tc.name)
	}
}

func TestAdmit_RefusesDataLongerThanItsProtectionLeavesRoomFor(t *testing.T) {
	cases := []struct {
		name    string
		crypto  string
		dataLen int
		center  bool
		refused bool
	}{
		{"signed mode, last byte that fits", "0x11", intakeSignedLimit, false, false},
		{"signed mode, one byte too many", "0x11", intakeSignedLimit + 1, false, true},
		{"agnostic mode, last byte that fits", "0x41", intakeAgnosticLimit, false, false},
		{"agnostic mode, one byte too many", "0x41", intakeAgnosticLimit + 1, false, true},
		{"already protected data has the whole packet", "0x11", applayer.MaxDownlinkPayload, true, false},
		{"already protected data beyond the packet", "0x11", applayer.MaxDownlinkPayload + 1, true, true},
		{"plain mode has the whole packet", "0x00", applayer.MaxDownlinkPayload, false, false},
	}
	for _, tc := range cases {
		tx := newPreparationTx(t, tc.crypto, tc.dataLen)
		err := intakeFor(t, tx, nil).Admit(testutil.TestContext(), queuedCommand(tc.dataLen, tc.center))
		if tc.refused {
			assert.ErrorIs(t, err, storage.ErrPayloadExceedsLimit, tc.name)
		} else {
			assert.NoError(t, err, tc.name)
		}
	}
}

func TestAdmit_RefusesNothingWhereTheCheckCannotApply(t *testing.T) {
	tooLong := applayer.MaxDownlinkPayload

	previous := newPreparationTx(t, "0x11", tooLong)
	previous.endpoint.RulesStatus = models.RulesPrevious
	assert.NoError(t, intakeFor(t, previous, nil).Admit(testutil.TestContext(), queuedCommand(tooLong, false)), "previous rules only record")

	noDefinition := newPreparationTx(t, "0x11", tooLong)
	noDefinition.definition = nil
	assert.NoError(t, intakeFor(t, noDefinition, nil).Admit(testutil.TestContext(), queuedCommand(tooLong, false)), "no definition: the check when sending holds it")

	unknownFormat := queuedCommand(tooLong, false)
	unknownFormat.Format = 9
	assert.NoError(t, intakeFor(t, newPreparationTx(t, "0x11", tooLong), nil).Admit(testutil.TestContext(), unknownFormat))

	bound := queuedCommand(tooLong, false)
	bound.CntDepend = true
	assert.NoError(t, intakeFor(t, newPreparationTx(t, "0x11", tooLong), nil).Admit(testutil.TestContext(), bound), "data bound to numbers is never sealed")
}

func TestNewCommandIntake_NeedsEveryDependency(t *testing.T) {
	tx := newPreparationTx(t, "0x11", 1)
	_, err := NewCommandIntake(nil, fakeCommandDefinitions{}, intakeSources{}, intakeChain{})
	assert.ErrorIs(t, err, ErrNilCommandEndpoints)
	_, err = NewCommandIntake(fakeCommandEndpoints{tx}, nil, intakeSources{}, intakeChain{})
	assert.ErrorIs(t, err, ErrNilCommandDefinitions)
	_, err = NewCommandIntake(fakeCommandEndpoints{tx}, fakeCommandDefinitions{}, nil, intakeChain{})
	assert.ErrorIs(t, err, ErrNilCommandSources)
}

// namedByFingerprint knows one decision, under one key's counter.
type namedByFingerprint struct {
	known   models.KeyFingerprint
	decided *models.CommandSource
}

func (s namedByFingerprint) Get(_ context.Context, _, _ int64, fingerprint models.KeyFingerprint) (*models.CommandSource, error) {
	if !bytes.Equal(fingerprint, s.known) {
		return nil, storage.ErrNotFound
	}
	return s.decided, nil
}

func TestAdmit_ADeviceWhoseKeyIsErasedStillGetsTheDecisionOfItsKey(t *testing.T) {
	original := newPreparationTx(t, "0x51", 1)
	known := models.KeyFingerprint(applayer.CounterFingerprint(applayer.KeyCheckValue(preparationAppKey), preparationEUI.ToUint64()))
	decided := &models.CommandSource{Type: models.SourceKiloCenter, Revision: intakeRevision}

	erased := newPreparationTx(t, "0x51", 1)
	erased.endpoint.AppKey = nil
	erased.forwardKey = &models.ApplicationSessionKey{AppKeyCheck: applayer.KeyCheckValue(preparationAppKey), AttachCnt: 1}
	intake, err := NewCommandIntake(fakeCommandEndpoints{erased}, fakeCommandDefinitions{definition: erased.definition},
		namedByFingerprint{known: known, decided: decided}, intakeChain{reached: erased.forwardKey})
	require.NoError(t, err)
	dl := queuedCommand(1, false)
	require.NoError(t, intake.Admit(testutil.TestContext(), dl))

	require.NotNil(t, dl.SourceRevision, "the command is queued under the revision in force")
	assert.Equal(t, intakeRevision, *dl.SourceRevision)

	stored := queuedCommand(1, false)
	require.NoError(t, intakeFor(t, original, decided).Admit(testutil.TestContext(), stored))
	assert.Equal(t, stored.SourceRevision, dl.SourceRevision, "the same as before the key was erased")
}
