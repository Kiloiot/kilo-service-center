package activation

import (
	"context"
	"errors"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// Store changes the rules of one endpoint under its row lock.
type Store interface {
	History
	Approval(ctx context.Context, tenantID, endpointID int64) (*models.ActivationApproval, error)
	Blockers(ctx context.Context, tenantID, endpointID int64) ([]models.ActivationBlocker, error)
	StartDraining(ctx context.Context, approval *models.ActivationApproval) error
	CancelDraining(ctx context.Context, tenantID, endpointID int64) error
	Activate(ctx context.Context, tenantID, endpointID int64) ([]models.ActivationBlocker, error)
}

// History answers what an endpoint did under the previous rules.
type History interface {
	CommandsUndecided(ctx context.Context, tenantID, endpointID int64) (bool, error)
	CommandsSentBefore(ctx context.Context, tenantID, endpointID int64) (bool, error)
	PacketNumberUnproven(ctx context.Context, tenantID, endpointID int64) (bool, error)
}

// Endpoints reads one endpoint of a tenant.
type Endpoints interface {
	GetByEUI(ctx context.Context, tenantID int64, eui []byte) (*models.EndPoint, error)
}

// Definitions finds the payload definition an endpoint uses; nil when there is none.
type Definitions interface {
	ResolveIgnoringMode(ctx context.Context, tenantID int64, endpoint *models.EndPoint) (*models.Blueprint, error)
}

// HeldCommands takes back the commands base stations hold for an endpoint.
type HeldCommands interface {
	TakeBackHeldCommands(ctx context.Context, ownerTenantID int64, epEUI uint64)
}

// Holders names the base stations whose answer about a command of the endpoint is still open.
type Holders interface {
	StationsHoldingCommands(ctx context.Context, tenantID, endpointID int64) ([]models.EUI, error)
}

// Status is an endpoint's way to the new rules.
type Status struct {
	Endpoint *models.EndPoint
	// Approval is nil under the previous rules and for an endpoint created on the new ones.
	Approval *models.ActivationApproval
	Findings []Finding
}

// Request is what an administrator approves.
type Request struct {
	SetupNumber        int64
	SessionNumber      int64
	CorrectedPreAttach *bool
	UnprotectedPolicy  *models.UnprotectedPolicy
	ApprovedBy         string
}

// Service assesses endpoints and moves them to the new rules.
type Service struct {
	store       Store
	endpoints   Endpoints
	definitions Definitions
	held        HeldCommands
	holders     Holders
}

// NewService creates the service; every dependency is required.
func NewService(store Store, endpoints Endpoints, definitions Definitions, held HeldCommands, holders Holders) (*Service, error) {
	if store == nil || endpoints == nil || definitions == nil || held == nil || holders == nil {
		return nil, errMissingDependency
	}
	return &Service{store: store, endpoints: endpoints, definitions: definitions, held: held, holders: holders}, nil
}

// Assess reports the endpoint's present state and what speaks against the switch; it changes nothing.
func (s *Service) Assess(ctx context.Context, tenantID int64, eui models.EUI) (*Status, error) {
	endpoint, err := s.endpoints.GetByEUI(ctx, tenantID, eui[:])
	if err != nil {
		return nil, err
	}
	approval, err := s.store.Approval(ctx, tenantID, endpoint.ID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return nil, err
	}
	findings, err := s.registrationFindings(ctx, tenantID, endpoint, approval)
	if err != nil {
		return nil, err
	}
	blockers, err := s.store.Blockers(ctx, tenantID, endpoint.ID)
	if err != nil {
		return nil, err
	}
	open := openWork(blockers)
	if err := s.nameHolders(ctx, tenantID, endpoint.ID, open); err != nil {
		return nil, err
	}
	return &Status{Endpoint: endpoint, Approval: approval, Findings: append(findings, open...)}, nil
}

// nameHolders adds the base stations to the finding that waits for them.
func (s *Service) nameHolders(ctx context.Context, tenantID, endpointID int64, open []Finding) error {
	for i := range open {
		if open[i].Code != string(models.ActivationBlockedByStationDownlink) {
			continue
		}
		stations, err := s.holders.StationsHoldingCommands(ctx, tenantID, endpointID)
		if err != nil {
			return fmt.Errorf("%s: %w", errWrapReadHolders, err)
		}
		open[i].BaseStations = stations
	}
	return nil
}

// StartDraining records the approval; ErrBlocked when the approved state would not fit the new rules.
func (s *Service) StartDraining(ctx context.Context, tenantID int64, eui models.EUI, request Request) (*Status, error) {
	endpoint, err := s.endpoints.GetByEUI(ctx, tenantID, eui[:])
	if err != nil {
		return nil, err
	}
	approval := &models.ActivationApproval{
		EndpointID: endpoint.ID, TenantID: tenantID, SetupNumber: request.SetupNumber, SessionNumber: request.SessionNumber,
		CorrectedPreAttach: request.CorrectedPreAttach, UnprotectedPolicy: request.UnprotectedPolicy, ApprovedBy: request.ApprovedBy,
	}
	if err := s.requireFit(ctx, tenantID, endpoint, approval); err != nil {
		return nil, err
	}
	if err := s.store.StartDraining(ctx, approval); err != nil {
		return nil, err
	}
	s.held.TakeBackHeldCommands(ctx, tenantID, eui.ToUint64())
	return s.Assess(ctx, tenantID, eui)
}

// CancelDraining returns the endpoint to the previous rules.
func (s *Service) CancelDraining(ctx context.Context, tenantID int64, eui models.EUI) (*Status, error) {
	endpoint, err := s.endpoints.GetByEUI(ctx, tenantID, eui[:])
	if err != nil {
		return nil, err
	}
	if err := s.store.CancelDraining(ctx, tenantID, endpoint.ID); err != nil {
		return nil, err
	}
	return s.Assess(ctx, tenantID, eui)
}

// Activate switches a drained endpoint; with work still open the status keeps draining and names it.
func (s *Service) Activate(ctx context.Context, tenantID int64, eui models.EUI) (*Status, error) {
	before, err := s.Assess(ctx, tenantID, eui)
	if err != nil {
		return nil, err
	}
	if before.Approval != nil && before.Endpoint.RulesStatus == models.RulesDraining {
		if err := s.requireFit(ctx, tenantID, before.Endpoint, before.Approval); err != nil {
			return nil, err
		}
	}
	if _, err := s.store.Activate(ctx, tenantID, before.Endpoint.ID); err != nil {
		return nil, err
	}
	return s.Assess(ctx, tenantID, eui)
}

func (s *Service) requireFit(ctx context.Context, tenantID int64, endpoint *models.EndPoint, approval *models.ActivationApproval) error {
	findings, err := s.registrationFindings(ctx, tenantID, endpoint, approval)
	if err != nil {
		return err
	}
	if blocked(findings) {
		return ErrBlocked
	}
	return nil
}

// registrationFindings assesses the endpoint as it will be with the approved correction.
func (s *Service) registrationFindings(
	ctx context.Context, tenantID int64, endpoint *models.EndPoint, approval *models.ActivationApproval,
) ([]Finding, error) {
	facts := Facts{Endpoint: endpoint}
	if approval != nil {
		facts.UnprotectedPolicy = approval.UnprotectedPolicy
		if approval.CorrectedPreAttach != nil {
			corrected := *endpoint
			corrected.PreAttach = *approval.CorrectedPreAttach
			facts.Endpoint = &corrected
		}
	}
	var err error
	if facts.UndecidedSource, err = s.store.CommandsUndecided(ctx, tenantID, endpoint.ID); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapReadCommandSource, err)
	}
	if facts.CommandsSent, err = s.store.CommandsSentBefore(ctx, tenantID, endpoint.ID); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapReadSentCommands, err)
	}
	if facts.PacketNumberUnproven, err = s.store.PacketNumberUnproven(ctx, tenantID, endpoint.ID); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapReadPacketNumber, err)
	}
	definition, err := s.definitions.ResolveIgnoringMode(ctx, tenantID, endpoint)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapResolveDefinition, err)
	}
	if definition != nil {
		if facts.Definition, err = blueprint.ParseSpec(definition.SpecJSON); err != nil {
			return nil, fmt.Errorf("%s: %w", errWrapParseDefinition, err)
		}
	}
	return Assess(facts), nil
}
