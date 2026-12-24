package activation

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const testTenant = int64(42)

var testEUI = models.EUI{0x70, 0xB3, 0xD5, 0x67, 0x70, 0xAA, 0x03, 0x01}

// memoryStore keeps one endpoint and its approval the way the database does.
type memoryStore struct {
	endpoint models.EndPoint
	spec     string
	approval *models.ActivationApproval
	open     []models.ActivationBlocker
	// undecided is whether an application center queued commands nobody decided about.
	undecided bool
	// sent is whether a command of the company was handed to a base station.
	sent bool
	// unproven is whether no signature vouches for the highest packet number heard.
	unproven bool
	// holders are the base stations that still hold a command.
	holders []models.EUI
}

func (m *memoryStore) GetByEUI(_ context.Context, tenantID int64, _ []byte) (*models.EndPoint, error) {
	if tenantID != testTenant {
		return nil, storage.ErrNotFound
	}
	stored := m.endpoint
	return &stored, nil
}

func (m *memoryStore) ResolveIgnoringMode(context.Context, int64, *models.EndPoint) (*models.Blueprint, error) {
	if m.spec == "" {
		return nil, nil
	}
	return &models.Blueprint{SpecJSON: []byte(m.spec)}, nil
}

func (m *memoryStore) Approval(context.Context, int64, int64) (*models.ActivationApproval, error) {
	if m.approval == nil {
		return nil, storage.ErrNotFound
	}
	return m.approval, nil
}

func (m *memoryStore) CommandsSentBefore(context.Context, int64, int64) (bool, error) {
	return m.sent, nil
}

func (m *memoryStore) PacketNumberUnproven(context.Context, int64, int64) (bool, error) {
	return m.unproven, nil
}

func (m *memoryStore) Blockers(context.Context, int64, int64) ([]models.ActivationBlocker, error) {
	return m.open, nil
}

func (m *memoryStore) StationsHoldingCommands(context.Context, int64, int64) ([]models.EUI, error) {
	return m.holders, nil
}

func (m *memoryStore) CommandsUndecided(context.Context, int64, int64) (bool, error) {
	return m.undecided, nil
}

func (m *memoryStore) StartDraining(_ context.Context, approval *models.ActivationApproval) error {
	m.approval, m.endpoint.RulesStatus = approval, models.RulesDraining
	return nil
}

func (m *memoryStore) CancelDraining(context.Context, int64, int64) error {
	m.approval, m.endpoint.RulesStatus = nil, models.RulesPrevious
	return nil
}

func (m *memoryStore) Activate(context.Context, int64, int64) ([]models.ActivationBlocker, error) {
	if len(m.open) == 0 {
		m.endpoint.RulesStatus = models.RulesActive
	}
	return m.open, nil
}

// definition is a payload definition with one reading format per mode.
func definition(modes ...string) string {
	spec := `{"version":"1.0","typeEui":"70B3D56770110001","uplink":[`
	for i, mode := range modes {
		if i > 0 {
			spec += ","
		}
		spec += `{"id":` + string(rune('0'+i)) + `,"crypto":` + mode + `,"payload":[{"name":"v","size":8,"type":"uint"}]}`
	}
	return spec + `]}`
}

func newTestService(t *testing.T, store *memoryStore) *Service {
	t.Helper()
	service, err := NewService(store, store, store, &heldCommandsSpy{}, store)
	require.NoError(t, err)
	return service
}

func codesOf(findings []Finding) []string {
	codes := make([]string, 0, len(findings))
	for _, finding := range findings {
		codes = append(codes, finding.Code)
	}
	return codes
}

func TestAssess_NamesWhatSpeaksAgainstTheSwitch(t *testing.T) {
	ready := models.ApplicationKeyReady
	cases := []struct {
		name     string
		endpoint models.EndPoint
		spec     string
		want     []string
		blocked  bool
	}{
		{"joined and signed", models.EndPoint{Bidi: true, ApplicationKeyStatus: ready}, definition("17"), []string{}, false},
		{"send-only with its permanent key", models.EndPoint{PreAttach: true, ApplicationKeyStatus: ready}, definition("65"),
			[]string{codePermanentNetworkKey}, false},
		{"send-only without the mark", models.EndPoint{ApplicationKeyStatus: ready}, definition("17"),
			[]string{codeSendOnlyWithoutPermanentKey}, true},
		{"rolling key without a join", models.EndPoint{PreAttach: true, ApplicationKeyStatus: ready}, definition("49"),
			[]string{codeRollingKeyWithoutJoin, codePermanentNetworkKey}, true},
		{"rolling and fixed key", models.EndPoint{Bidi: true, ApplicationKeyStatus: ready}, definition("17", "49"),
			[]string{codeRollingAndFixedKey}, true},
		{"one plain format", models.EndPoint{Bidi: true, ApplicationKeyStatus: ready}, definition("17", "0"),
			[]string{codeUnprotectedFormat}, true},
		{"encrypted but not signed", models.EndPoint{Bidi: true, ApplicationKeyStatus: ready}, definition("1"),
			[]string{codeUnprotectedFormat}, true},
		{"no key for a signed format", models.EndPoint{Bidi: true, ApplicationKeyStatus: models.ApplicationKeyNotSet}, definition("17"),
			[]string{codeNoApplicationKey}, false},
		{"no definition proves nothing", models.EndPoint{Bidi: true, ApplicationKeyStatus: ready}, "",
			[]string{codeUnprotectedFormat, codeNoDefinition}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, err := newTestService(t, &memoryStore{endpoint: tc.endpoint, spec: tc.spec}).Assess(testutil.TestContext(), testTenant, testEUI)
			require.NoError(t, err)
			assert.Equal(t, tc.want, codesOf(status.Findings))
			assert.Equal(t, tc.blocked, blocked(status.Findings))
		})
	}
}

func TestAssess_CommandsOfAnApplicationCenterNobodyDecidedAboutOnlyWarn(t *testing.T) {
	store := &memoryStore{endpoint: models.EndPoint{Bidi: true, ApplicationKeyStatus: models.ApplicationKeyReady}, spec: definition("17"), undecided: true}

	status, err := newTestService(t, store).Assess(testutil.TestContext(), testTenant, testEUI)

	require.NoError(t, err)
	assert.Equal(t, []string{codeCommandsWithoutSource}, codesOf(status.Findings))
	assert.False(t, blocked(status.Findings), "the commands wait, the switch does not")
}

func TestSwitch_FollowsTheApproval(t *testing.T) {
	ctx := testutil.TestContext()
	store := &memoryStore{
		endpoint: models.EndPoint{ApplicationKeyStatus: models.ApplicationKeyReady, SetupNumber: 1, RulesStatus: models.RulesPrevious},
		spec:     definition("17", "0"), open: []models.ActivationBlocker{models.ActivationBlockedByStationDownlink},
	}
	service := newTestService(t, store)
	corrected, policy := true, models.UnprotectedDeliver

	_, err := service.StartDraining(ctx, testTenant, testEUI, Request{SetupNumber: 1, UnprotectedPolicy: &policy, ApprovedBy: "admin"})
	require.ErrorIs(t, err, ErrBlocked, "a send-only endpoint without the mark needs the correction")
	_, err = service.StartDraining(ctx, testTenant, testEUI, Request{SetupNumber: 1, CorrectedPreAttach: &corrected, ApprovedBy: "admin"})
	require.ErrorIs(t, err, ErrBlocked, "unprotected data needs an answer")
	assert.Equal(t, models.RulesPrevious, store.endpoint.RulesStatus)

	status, err := service.StartDraining(ctx, testTenant, testEUI,
		Request{SetupNumber: 1, CorrectedPreAttach: &corrected, UnprotectedPolicy: &policy, ApprovedBy: "admin"})
	require.NoError(t, err)
	assert.Equal(t, models.RulesDraining, status.Endpoint.RulesStatus)

	status, err = service.Activate(ctx, testTenant, testEUI)
	require.NoError(t, err)
	assert.Equal(t, models.RulesDraining, status.Endpoint.RulesStatus, "a held downlink keeps it draining")
	assert.Contains(t, codesOf(status.Findings), string(models.ActivationBlockedByStationDownlink))

	store.open, store.spec = nil, definition("17", "49")
	_, err = service.Activate(ctx, testTenant, testEUI)
	require.ErrorIs(t, err, ErrBlocked, "a definition edited while draining is assessed again")

	store.spec = definition("17", "0")
	status, err = service.Activate(ctx, testTenant, testEUI)
	require.NoError(t, err)
	assert.Equal(t, models.RulesActive, status.Endpoint.RulesStatus)
}

func TestAssess_AnotherTenantsEndpointIsNotFound(t *testing.T) {
	_, err := newTestService(t, &memoryStore{}).Assess(testutil.TestContext(), testTenant+1, testEUI)
	require.ErrorIs(t, err, storage.ErrNotFound)
}

func TestEveryKindOfOpenWorkHasAMessage(t *testing.T) {
	for _, blocker := range []models.ActivationBlocker{
		models.ActivationBlockedByStationDownlink, models.ActivationBlockedByOpenReading, models.ActivationBlockedByUnknownCounters,
		models.ActivationBlockedByUncertainTransmission, models.ActivationBlockedByMissingJoin,
	} {
		assert.NotEmpty(t, openWorkMessages[blocker], blocker)
	}
}

// heldCommandsSpy records the endpoints whose held commands were asked back.
type heldCommandsSpy struct{ taken []uint64 }

func (h *heldCommandsSpy) TakeBackHeldCommands(_ context.Context, _ int64, epEUI uint64) {
	h.taken = append(h.taken, epEUI)
}

func TestStartDraining_AsksTheStationsToGiveBackTheCommandsTheyHold(t *testing.T) {
	store := &memoryStore{endpoint: models.EndPoint{Bidi: true, ApplicationKeyStatus: models.ApplicationKeyReady}, spec: definition("17")}
	held := &heldCommandsSpy{}
	service, err := NewService(store, store, store, held, store)
	require.NoError(t, err)

	_, err = service.StartDraining(testutil.TestContext(), testTenant, testEUI, Request{ApprovedBy: "admin"})

	require.NoError(t, err)
	assert.Equal(t, []uint64{testEUI.ToUint64()}, held.taken)
}

func TestStartDraining_ABlockedStartTakesNothingBack(t *testing.T) {
	store := &memoryStore{endpoint: models.EndPoint{ApplicationKeyStatus: models.ApplicationKeyReady}, spec: definition("17")}
	held := &heldCommandsSpy{}
	service, err := NewService(store, store, store, held, store)
	require.NoError(t, err)

	_, err = service.StartDraining(testutil.TestContext(), testTenant, testEUI, Request{ApprovedBy: "admin"})

	require.ErrorIs(t, err, ErrBlocked)
	assert.Empty(t, held.taken)
}

// commandDefinition has a downlink format of the given mode.
func commandDefinition(mode string) string {
	return `{"version":"1.0","typeEui":"70B3D56770110001","uplink":[],"downlink":[{"id":1,"crypto":` + mode +
		`,"payload":[{"name":"v","size":8,"type":"uint"}]}]}`
}

func TestAssess_NamesCommandsSentBeforeTheSwitchOnlyWhereTheFormatHasItsOwnCounter(t *testing.T) {
	cases := []struct {
		name string
		spec string
		sent bool
		want []string
	}{
		{"own counter with history", commandDefinition("65"), true, []string{codeCommandNumbersUnknown}},
		{"rolling own counter with history", commandDefinition("81"), true, []string{codeCommandNumbersUnknown}},
		{"network counter with history", commandDefinition("17"), true, []string{}},
		{"own counter without history", commandDefinition("65"), false, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &memoryStore{endpoint: models.EndPoint{Bidi: true, ApplicationKeyStatus: models.ApplicationKeyReady}, spec: tc.spec, sent: tc.sent}
			status, err := newTestService(t, store).Assess(testutil.TestContext(), testTenant, testEUI)
			require.NoError(t, err)
			assert.Equal(t, tc.want, codesOf(status.Findings))
			assert.False(t, blocked(status.Findings), "the commands wait, the switch does not")
		})
	}
}

func TestAssess_NamesAPacketNumberNobodyProved(t *testing.T) {
	store := &memoryStore{endpoint: models.EndPoint{Bidi: true, ApplicationKeyStatus: models.ApplicationKeyReady}, spec: definition("17"), unproven: true}

	status, err := newTestService(t, store).Assess(testutil.TestContext(), testTenant, testEUI)

	require.NoError(t, err)
	assert.Equal(t, []string{codePacketNumberUnproven}, codesOf(status.Findings))
	assert.False(t, blocked(status.Findings), "the administrator decides")
}

func TestAssess_NamesTheStationsThatStillHoldACommand(t *testing.T) {
	holder := models.EUI{0x70, 0xB3, 0xD5, 0x67, 0x70, 0x00, 0xAA, 0x01}
	store := &memoryStore{
		endpoint: models.EndPoint{ID: 7, EUI: testEUI, PreAttach: true}, holders: []models.EUI{holder},
		open: []models.ActivationBlocker{models.ActivationBlockedByOpenReading, models.ActivationBlockedByStationDownlink},
	}

	status, err := newTestService(t, store).Assess(testutil.TestContext(), testTenant, testEUI)

	require.NoError(t, err)
	named := map[string][]models.EUI{}
	for _, finding := range status.Findings {
		if len(finding.BaseStations) > 0 {
			named[finding.Code] = finding.BaseStations
		}
	}
	assert.Equal(t, map[string][]models.EUI{string(models.ActivationBlockedByStationDownlink): {holder}}, named)
}
