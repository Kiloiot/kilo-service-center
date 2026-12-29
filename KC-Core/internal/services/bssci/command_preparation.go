package bssciservices

import (
	"context"
	"errors"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/applayer"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/protection"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/scheduler"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// CommandEndpoints reads an endpoint before the transaction, to resolve its definition outside it.
type CommandEndpoints interface {
	GetByEUI(ctx context.Context, tenantID int64, eui []byte) (*models.EndPoint, error)
}

// CommandDefinitions is the definition of an endpoint, the one its readings are decoded with.
type CommandDefinitions interface {
	ResolveForReading(ctx context.Context, tenantID int64, endpoint *models.EndPoint) (*models.Blueprint, error)
}

// CommandEndpointLock locks an endpoint's row and reads it under the lock; every preparation takes it first.
type CommandEndpointLock interface {
	LockEndpoint(ctx context.Context, tenantID int64, epEUI []byte) (*models.EndPoint, error)
}

// CommandQueue is the endpoint's queue of waiting commands inside one preparation.
type CommandQueue interface {
	PendingDownlinks(ctx context.Context, tenantID int64, epEUI []byte, limit int) ([]*storage.DownlinkMessage, error)
	ReserveDownlink(ctx context.Context, dl *storage.DownlinkMessage, tenantID int64, bsEUI uint64) error
	HoldDownlink(ctx context.Context, tenantID, queID int64, reason models.HoldReason) error
}

// CommandProtection is what protecting a command reads and spends.
type CommandProtection interface {
	HasActiveSession(ctx context.Context, endpointID int64) (bool, error)
	ForwardKey(ctx context.Context, tenantID, endpointID int64) (*models.ApplicationSessionKey, error)
	StationHoldsEndpoint(ctx context.Context, stationSessionID, endpointID int64) (bool, error)
	CommandSource(ctx context.Context, tenantID, endpointID int64, fingerprint models.KeyFingerprint) (*models.CommandSource, error)
	ReserveApplicationCounter(ctx context.Context, fingerprint models.KeyFingerprint) (uint32, error)
	RequireNewKey(ctx context.Context, tenantID, endpointID int64) error
	Reading(ctx context.Context, tenantID int64, readingID string) (*models.ReadingFacts, error)
}

// CommandAttempts records an attempt with its final bytes.
type CommandAttempts interface {
	InsertAttempt(ctx context.Context, attempt *models.DownlinkAttempt) error
}

// CommandPreparationTx is everything one preparation does inside its transaction.
type CommandPreparationTx interface {
	CommandEndpointLock
	CommandQueue
	CommandProtection
	CommandAttempts
}

// CommandPreparationRunner runs a preparation in one transaction that commits when fn returns nil.
type CommandPreparationRunner interface {
	Run(ctx context.Context, fn func(CommandPreparationTx) error) error
}

// commandSearchDepth is how many commands of the queue a preparation looks through, in queue order, for one that may go.
const commandSearchDepth = 8

// WindowTiming is the time budget of a handover before an endpoint's reception window.
type WindowTiming struct {
	Transport    time.Duration
	Lead         time.Duration
	MaxSampleAge time.Duration
}

// PrepareRequest is the opportunity a command is prepared for: a station that can carry it now and, for data
// bound to a telegram's number, the reading whose window it would fill.
type PrepareRequest struct {
	TenantID  int64
	EpEUI     uint64
	StationID uint64
	// StationSessionID is the database id of the station's present session.
	StationSessionID int64
	// ReadingID is empty when no reading offers a window.
	ReadingID string
	Clock     *scheduler.ClockSample
}

// PreparedCommand is a command reserved for a station, with the exact bytes of its attempt.
type PreparedCommand struct {
	Downlink *storage.DownlinkMessage
	Attempt  *models.DownlinkAttempt
	// Counted is true when the attempt carries a packet counter the station must match.
	Counted bool
}

// CommandPreparer reserves the next command of an endpoint for a station and seals it, in one transaction.
type CommandPreparer struct {
	endpoints   CommandEndpoints
	definitions CommandDefinitions
	runner      CommandPreparationRunner
	timing      WindowTiming
	now         func() time.Time
}

// NewCommandPreparer creates the preparer.
func NewCommandPreparer(
	endpoints CommandEndpoints, definitions CommandDefinitions, runner CommandPreparationRunner, timing WindowTiming, now func() time.Time,
) (*CommandPreparer, error) {
	switch {
	case endpoints == nil:
		return nil, ErrNilCommandEndpoints
	case definitions == nil:
		return nil, ErrNilCommandDefinitions
	case runner == nil:
		return nil, ErrNilPreparationRunner
	case now == nil:
		return nil, ErrNilDispatcherClock
	}
	return &CommandPreparer{endpoints: endpoints, definitions: definitions, runner: runner, timing: timing, now: now}, nil
}

// Prepare returns the prepared command, or nil with no error when nothing may be sent now; a command that
// waits has its visible reason recorded.
func (p *CommandPreparer) Prepare(ctx context.Context, req PrepareRequest) (*PreparedCommand, error) {
	known, err := p.endpoints.GetByEUI(ctx, req.TenantID, mioty.EUI64Bytes(req.EpEUI))
	if err != nil {
		return nil, err
	}
	// Read before the transaction opens: a second connection inside it could exhaust the pool.
	definition, err := p.definitions.ResolveForReading(ctx, req.TenantID, known)
	if err != nil {
		return nil, err
	}
	spec := specOf(definition)
	var prepared *PreparedCommand
	err = p.runner.Run(ctx, func(tx CommandPreparationTx) error {
		var err error
		prepared, err = p.prepareIn(ctx, tx, req, known.SetupNumber, spec)
		return err
	})
	if err != nil {
		return nil, err
	}
	return prepared, nil
}

func (p *CommandPreparer) prepareIn(
	ctx context.Context, tx CommandPreparationTx, req PrepareRequest, resolvedSetup int64, spec *blueprint.Spec,
) (*PreparedCommand, error) {
	euiBytes := mioty.EUI64Bytes(req.EpEUI)
	endpoint, err := tx.LockEndpoint(ctx, req.TenantID, euiBytes)
	if err != nil || !endpoint.RulesStatus.New() || endpoint.SetupNumber != resolvedSetup {
		return nil, err
	}
	queue, err := tx.PendingDownlinks(ctx, req.TenantID, euiBytes, commandSearchDepth)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	held, err := tx.StationHoldsEndpoint(ctx, req.StationSessionID, endpoint.ID)
	if err != nil {
		return nil, err
	}
	if !held {
		return nil, tx.HoldDownlink(ctx, req.TenantID, queue[0].QueID, models.HoldStationUnclear)
	}
	for _, dl := range queue {
		prepared, endsSearch, err := p.prepareCommand(ctx, tx, endpoint, dl, req, spec)
		if err != nil || prepared != nil || endsSearch {
			return prepared, err
		}
	}
	return nil, nil
}

// prepareCommand prepares one command of the queue; endsSearch is true when the commands behind it cannot be sent
// either, because what holds it holds the whole endpoint. A command that waits for a reason of its own has the reason
// recorded and lets the next one try.
func (p *CommandPreparer) prepareCommand(
	ctx context.Context, tx CommandPreparationTx, endpoint *models.EndPoint, dl *storage.DownlinkMessage, req PrepareRequest,
	spec *blueprint.Spec,
) (prepared *PreparedCommand, endsSearch bool, err error) {
	attempt, reason, err := p.attemptFor(ctx, tx, endpoint, dl, req, spec)
	if err != nil {
		return nil, true, err
	}
	if attempt == nil {
		if reason == "" {
			return nil, true, nil
		}
		return nil, reason.EndpointWide(), tx.HoldDownlink(ctx, req.TenantID, dl.QueID, reason)
	}
	if err := tx.HoldDownlink(ctx, req.TenantID, dl.QueID, ""); err != nil {
		return nil, true, err
	}
	if err := tx.ReserveDownlink(ctx, dl, req.TenantID, req.StationID); err != nil {
		return nil, true, err
	}
	if err := tx.InsertAttempt(ctx, attempt); err != nil {
		return nil, true, err
	}
	return &PreparedCommand{Downlink: dl, Attempt: attempt, Counted: attempt.Counter != nil}, true, nil
}

// attemptFor builds the attempt of the command, or says why it waits; both empty means nothing is due now and
// nothing needs saying.
func (p *CommandPreparer) attemptFor(
	ctx context.Context, tx CommandPreparationTx, endpoint *models.EndPoint, dl *storage.DownlinkMessage, req PrepareRequest,
	spec *blueprint.Spec,
) (*models.DownlinkAttempt, models.HoldReason, error) {
	if carriesNoData(dl) {
		return p.acknowledgment(endpoint, dl, req), "", nil
	}
	if dl.CntDepend {
		return nil, models.HoldCounterBound, nil
	}
	data, reason := commandData(dl)
	if reason != "" {
		return nil, reason, nil
	}
	verdict := protection.Decide(protection.Facts{
		Direction: protection.Downlink, Spec: spec, FormatID: dl.Format, Policy: endpoint.UnprotectedPolicy, Checked: true,
	})
	if !verdict.Accepted {
		return nil, verdict.Reason, nil
	}
	base := &models.DownlinkAttempt{
		TenantID: req.TenantID, DownlinkID: dl.ID, EndpointID: endpoint.ID, SetupNumber: endpoint.SetupNumber,
		SessionNumber: endpoint.SessionNumber, Format: int(dl.Format), CryptoMode: int(verdict.Mode), SourceRevision: dl.SourceRevision,
		Payload: data,
	}
	mode := verdict.Mode.Describe()
	if verdict.Mode == blueprint.CryptoModeNone {
		return base, "", nil
	}
	return p.sealed(ctx, tx, endpoint, dl, req, base, mode)
}

func (p *CommandPreparer) sealed(
	ctx context.Context, tx CommandPreparationTx, endpoint *models.EndPoint, dl *storage.DownlinkMessage,
	req PrepareRequest, attempt *models.DownlinkAttempt, mode blueprint.ModeDescription,
) (*models.DownlinkAttempt, models.HoldReason, error) {
	sealer, found := applayer.SealerFor(mode.Mode)
	if !found {
		return nil, models.HoldInvalidMode, nil
	}
	if reason := keyReason(endpoint); reason != "" {
		return nil, reason, nil
	}
	overTheAir, reached, err := p.chain(ctx, tx, endpoint, mode)
	if err != nil {
		return nil, "", err
	}
	keyCheck, held := keyCheckOf(endpoint, reached)
	if !held {
		return nil, models.HoldKeyNotReady, nil
	}
	fingerprint, _ := chainFingerprint(endpoint, reached)
	source, err := tx.CommandSource(ctx, req.TenantID, endpoint.ID, fingerprint)
	if err != nil {
		return nil, "", err
	}
	if reason := protection.CheckSource(commandSourceOf(dl), source, false); reason != "" {
		return nil, reason, nil
	}
	if len(attempt.Payload) > applayer.PlainLimit(mode) {
		return nil, models.HoldSizeExceeded, nil
	}
	key, err := commandSessionKey(endpoint, overTheAir, mode.ForwardSecret, reached, keyCheck)
	if err != nil {
		if keyNotReady(err) {
			return nil, models.HoldKeyNotReady, nil
		}
		return nil, "", err
	}
	counter, reason, err := p.counter(ctx, tx, endpoint, req, attempt, mode, fingerprint)
	if counter == nil {
		return nil, reason, err
	}
	sealedBytes, err := sealer.Seal(applayer.SealInput{SessionKey: key, EpEUI: endpoint.EUI.ToUint64(), Counter: *counter, Data: attempt.Payload})
	if err != nil {
		return nil, "", err
	}
	attempt.Payload = sealedBytes
	number := int64(*counter)
	attempt.Counter = &number
	attempt.KeyFingerprint = fingerprint
	return attempt, "", nil
}

// counter gives the number the command is sealed under: the number of the uplink whose window it fills, or the
// next number of the application key. Nil with an empty reason means no window is on offer.
func (p *CommandPreparer) counter(
	ctx context.Context, tx CommandPreparationTx, endpoint *models.EndPoint, req PrepareRequest,
	attempt *models.DownlinkAttempt, mode blueprint.ModeDescription, fingerprint models.KeyFingerprint,
) (*uint32, models.HoldReason, error) {
	if mode.Counter == blueprint.CounterApplication {
		kind := models.PacketCounterApplication
		attempt.CounterKind = &kind
		number, err := tx.ReserveApplicationCounter(ctx, fingerprint)
		switch {
		case errors.Is(err, storage.ErrCounterUnproven):
			return nil, models.HoldCounterUnproven, nil
		case errors.Is(err, storage.ErrCounterExhausted):
			return nil, models.HoldNeedsNewKey, tx.RequireNewKey(ctx, req.TenantID, endpoint.ID)
		case err != nil:
			return nil, "", err
		}
		return &number, "", nil
	}
	return p.readingCounter(ctx, tx, endpoint, req, attempt)
}

func (p *CommandPreparer) readingCounter(
	ctx context.Context, tx CommandPreparationTx, endpoint *models.EndPoint, req PrepareRequest, attempt *models.DownlinkAttempt,
) (*uint32, models.HoldReason, error) {
	if req.ReadingID == "" {
		return nil, "", nil
	}
	reading, err := tx.Reading(ctx, req.TenantID, req.ReadingID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, models.HoldWindowNotProvable, nil
	}
	if err != nil {
		return nil, "", err
	}
	if reading.SetupNumber != endpoint.SetupNumber || reading.SessionNumber != endpoint.SessionNumber {
		return nil, "", nil
	}
	if req.Clock == nil {
		return nil, models.HoldWindowNotProvable, nil
	}
	now := p.now()
	inputs := scheduler.WindowInputs{
		RxTime: reading.RxTime, Mode: reading.Mode, Sample: *req.Clock, Now: now,
		Transport: p.timing.Transport, Lead: p.timing.Lead, MaxSampleAge: p.timing.MaxSampleAge,
	}
	latest, err := scheduler.LatestHandover(inputs)
	if err != nil {
		return nil, models.HoldWindowNotProvable, nil
	}
	if now.After(latest) {
		return nil, "", nil
	}
	kind := models.PacketCounterNetwork
	attempt.CounterKind = &kind
	attempt.LatestHandoverAt = &latest
	number := uint32(reading.PacketCnt) //nolint:gosec // G115: the packet counter column holds 32 bits
	return &number, "", nil
}

// chain reads whether the endpoint's attachment is over the air and, for a forward secret mode, how far its chain has come.
func (p *CommandPreparer) chain(
	ctx context.Context, tx CommandPreparationTx, endpoint *models.EndPoint, mode blueprint.ModeDescription,
) (bool, *models.ApplicationSessionKey, error) {
	overTheAir, err := tx.HasActiveSession(ctx, endpoint.ID)
	if err != nil || !overTheAir || !mode.ForwardSecret {
		return overTheAir, nil, err
	}
	reached, err := tx.ForwardKey(ctx, endpoint.TenantID, endpoint.ID)
	return overTheAir, reached, err
}

// carriesNoData tells a pure acknowledgment: a command without data has no definition, source, protection or number.
func carriesNoData(dl *storage.DownlinkMessage) bool {
	for _, payload := range dl.UserData {
		if len(payload) > 0 {
			return false
		}
	}
	return len(dl.Payload) == 0
}

// acknowledgment is the attempt of a command without data: sent plain, under no mode and no number.
func (p *CommandPreparer) acknowledgment(endpoint *models.EndPoint, dl *storage.DownlinkMessage, req PrepareRequest) *models.DownlinkAttempt {
	return &models.DownlinkAttempt{
		TenantID: req.TenantID, DownlinkID: dl.ID, EndpointID: endpoint.ID, SetupNumber: endpoint.SetupNumber,
		SessionNumber: endpoint.SessionNumber, Format: int(dl.Format), CryptoMode: int(blueprint.CryptoModeNone), Payload: []byte{},
	}
}

// commandData is the one application payload a command carries.
func commandData(dl *storage.DownlinkMessage) ([]byte, models.HoldReason) {
	payloads := dl.UserData
	if len(payloads) == 0 && len(dl.Payload) > 0 {
		payloads = [][]byte{dl.Payload}
	}
	if len(payloads) != 1 {
		return nil, models.HoldSizeExceeded
	}
	return payloads[0], ""
}

func keyReason(endpoint *models.EndPoint) models.HoldReason {
	switch endpoint.ApplicationKeyStatus {
	case models.ApplicationKeyReady:
		return ""
	case models.ApplicationKeyNeedsNewKey:
		return models.HoldNeedsNewKey
	default:
		return models.HoldKeyNotReady
	}
}

func commandSourceOf(dl *storage.DownlinkMessage) protection.CommandSource {
	source := protection.CommandSource{Type: models.SourceType(dl.SourceType)}
	if dl.SourceRevision != nil {
		source.Revision = *dl.SourceRevision
	}
	return source
}

// specOf is the endpoint's definition as the readings use it; nil when it has none or an unusable one.
func specOf(definition *models.Blueprint) *blueprint.Spec {
	if definition == nil {
		return nil
	}
	spec, err := blueprint.ParseSpec(definition.SpecJSON)
	if err != nil {
		return nil
	}
	return spec
}
