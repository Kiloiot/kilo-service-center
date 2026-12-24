package bssciservices

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/applayer"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/protection"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	errWrapParseCommandTenant   = "parse the tenant of a queued command"
	errWrapParseCommandEndpoint = "parse the endpoint of a queued command"
	// errFmtPayloadAgainstLimit wraps the refusal with the size and the limit it was measured against.
	errFmtPayloadAgainstLimit = "%w: %d bytes against %d"
)

// ErrNilCommandSources rejects a command intake built without a command source reader.
var ErrNilCommandSources = errors.New("command intake: command source reader is nil")

// ErrNilCommandKeyChain rejects a command intake built without a key chain reader.
var ErrNilCommandKeyChain = errors.New("command intake: key chain reader is nil")

// CommandSources reads who protects the commands of an endpoint under a key.
type CommandSources interface {
	Get(ctx context.Context, tenantID, endpointID int64, fingerprint models.KeyFingerprint) (*models.CommandSource, error)
}

// CommandKeyChain reads the key the forward secret chain of an endpoint has reached; storage.ErrNotFound before its first session.
type CommandKeyChain interface {
	Get(ctx context.Context, tenantID, endpointID int64) (*models.ApplicationSessionKey, error)
}

// CommandIntake settles who protects a command when it is queued and refuses data that its protection leaves no room for.
type CommandIntake struct {
	endpoints   CommandEndpoints
	definitions CommandDefinitions
	sources     CommandSources
	chain       CommandKeyChain
}

// NewCommandIntake creates the intake; every dependency is required.
func NewCommandIntake(endpoints CommandEndpoints, definitions CommandDefinitions, sources CommandSources, chain CommandKeyChain) (*CommandIntake, error) {
	switch {
	case endpoints == nil:
		return nil, ErrNilCommandEndpoints
	case definitions == nil:
		return nil, ErrNilCommandDefinitions
	case sources == nil:
		return nil, ErrNilCommandSources
	case chain == nil:
		return nil, ErrNilCommandKeyChain
	}
	return &CommandIntake{endpoints: endpoints, definitions: definitions, sources: sources, chain: chain}, nil
}

// Admit names the source of the command and the revision of it in force, which the queue stores with the command.
// An endpoint on the new rules also gets a command refused whose data is longer than its protection leaves room
// for, with storage.ErrPayloadExceedsLimit; the check when sending stays.
func (i *CommandIntake) Admit(ctx context.Context, dl *storage.DownlinkMessage) error {
	tenantID, err := strconv.ParseInt(dl.TenantID, 10, 64)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapParseCommandTenant, err)
	}
	eui, err := hex.DecodeString(dl.EPEUI)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapParseCommandEndpoint, err)
	}
	endpoint, err := i.endpoints.GetByEUI(ctx, tenantID, eui)
	if err != nil {
		return err
	}
	decided, err := i.decision(ctx, endpoint)
	if err != nil {
		return err
	}
	name(dl, decided)
	if !endpoint.RulesStatus.New() || dl.CntDepend {
		return nil
	}
	definition, err := i.definitions.ResolveForReading(ctx, tenantID, endpoint)
	if err != nil {
		return err
	}
	return refuseTooLong(dl, specOf(definition))
}

// decision is what was decided for the application key the endpoint's chain follows, nil when nothing was.
func (i *CommandIntake) decision(ctx context.Context, endpoint *models.EndPoint) (*models.CommandSource, error) {
	reached, err := i.chain.Get(ctx, endpoint.TenantID, endpoint.ID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return nil, err
	}
	fingerprint, held := chainFingerprint(endpoint, reached)
	if !held {
		return nil, nil
	}
	source, err := i.sources.Get(ctx, endpoint.TenantID, endpoint.ID, fingerprint)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil
	}
	return source, err
}

// name sets the source the command is queued under: what was decided for an application center's command, KiloCenter
// for any other, and the revision in force. Another center than the decided one gets no revision, so its command is held.
func name(dl *storage.DownlinkMessage, decided *models.CommandSource) {
	dl.SourceType = string(models.SourceKiloCenter)
	if dl.ACEUI != nil {
		dl.SourceType = string(models.SourceApplicationCenter)
	}
	if decided == nil {
		return
	}
	if dl.ACEUI != nil {
		dl.SourceType = string(decided.Type)
	}
	if dl.ACEUI != nil && decided.Type == models.SourceApplicationCenter && !bytes.Equal(decided.ACEUI, mioty.EUI64Bytes(*dl.ACEUI)) {
		return
	}
	dl.SourceRevision = &decided.Revision
}

// refuseTooLong refuses data longer than the format's protection leaves room for. Data of an application center
// arrives protected, so it has the whole packet; a format that cannot be read leaves the check to the sending.
func refuseTooLong(dl *storage.DownlinkMessage, spec *blueprint.Spec) error {
	verdict := protection.Decide(protection.Facts{Direction: protection.Downlink, Spec: spec, FormatID: dl.Format, Checked: true})
	if !verdict.Accepted && verdict.Reason != models.HoldProtectionWithheld {
		return nil
	}
	limit := applayer.MaxDownlinkPayload
	if mode := verdict.Mode.Describe(); models.SourceType(dl.SourceType) == models.SourceKiloCenter && mode.ProtectsSharedNetwork() {
		limit = applayer.PlainLimit(mode)
	}
	if len(dl.Payload) > limit {
		return fmt.Errorf(errFmtPayloadAgainstLimit, storage.ErrPayloadExceedsLimit, len(dl.Payload), limit)
	}
	return nil
}
