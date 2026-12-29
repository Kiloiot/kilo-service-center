package bssciservices

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/org"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/roaming"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

// UplinkOwner is the tenant and organization an uplink belongs to, with a context that carries both.
type UplinkOwner struct {
	TenantID int64
	OrgUUID  uuid.UUID
	Ctx      context.Context
}

// UplinkOwnerResolver finds who owns the endpoint an uplink came from; both ingest pipelines use it.
type UplinkOwnerResolver struct {
	roaming  bssci.RoamingService
	owners   bssci.EndpointOwnerResolver
	orgs     org.Resolver
	logger   logger.Logger
	tenantID int64
}

// NewUplinkOwnerResolver creates the resolver; roaming and orgs may be nil, owners is required.
func NewUplinkOwnerResolver(roamingSvc bssci.RoamingService, owners bssci.EndpointOwnerResolver, orgs org.Resolver, log logger.Logger, tenantID int64) (*UplinkOwnerResolver, error) {
	if owners == nil {
		return nil, ErrNilEndpointOwnerResolver
	}
	return &UplinkOwnerResolver{roaming: roamingSvc, owners: owners, orgs: orgs, logger: log, tenantID: tenantID}, nil
}

// Resolve returns the owner of the endpoint of payload.
func (r *UplinkOwnerResolver) Resolve(ctx context.Context, payload *bssci.UplinkPayload, opts bssci.UplinkIngestOptions) (*UplinkOwner, error) {
	tenantID, err := r.ownerTenant(ctx, payload, opts)
	if err != nil {
		return nil, err
	}
	if tenantID <= 0 {
		return nil, fmt.Errorf(errFmtInvalidResolvedTenant, tenantID, payload.EpEUI)
	}
	ownerCtx := pkgcontext.WithTenantID(ctx, tenantID)
	var orgUUID uuid.UUID
	if r.orgs != nil {
		orgUUID, err = r.orgs.GetDefaultOrgForTenant(ownerCtx, tenantID)
		if err != nil {
			r.logger.WarnContext(ownerCtx, bssci.LogBSSCIFailedToResolveOrganizationForUplink,
				logger.FieldTenantIDSnake, tenantID, logger.FieldError, err)
		}
	}
	if orgUUID != uuid.Nil {
		ownerCtx = pkgcontext.WithOrganizationID(ownerCtx, orgUUID)
	}
	return &UplinkOwner{TenantID: tenantID, OrgUUID: orgUUID, Ctx: ownerCtx}, nil
}

func (r *UplinkOwnerResolver) ownerTenant(ctx context.Context, payload *bssci.UplinkPayload, opts bssci.UplinkIngestOptions) (int64, error) {
	epEuiBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(epEuiBytes, payload.EpEUI)
	servingTenantID := r.tenantID
	if opts.ServingTenantID > 0 {
		servingTenantID = opts.ServingTenantID
	}
	if r.roaming == nil {
		var epEUI models.EUI
		copy(epEUI[:], epEuiBytes)
		owner, err := r.owners.ResolveOwner(ctx, epEUI)
		if errors.Is(err, storage.ErrNotFound) {
			return 0, fmt.Errorf(errFmtEndpointNotFoundDuringIngest, payload.EpEUI)
		}
		if err != nil {
			return 0, fmt.Errorf("%w: %w", errEndpointLookupFailed, err)
		}
		return owner.TenantID, nil
	}
	isRoaming, ownerTenantID, err := r.roaming.DetectAndValidateRoaming(ctx, epEuiBytes, servingTenantID)
	if errors.Is(err, roaming.ErrEndpointNotFound) {
		r.logger.WarnContext(ctx, bssci.LogBSSCIEndpointNotFoundDuringIngestTenantResolution, logger.FieldEpEuiSnake, payload.EpEUI)
		return 0, fmt.Errorf(errFmtEndpointNotFoundDuringIngest, payload.EpEUI)
	}
	if err != nil {
		r.logger.ErrorContext(ctx, bssci.LogBSSCIRoamingDetectionFailedDuringIngest, logger.FieldEpEuiSnake, payload.EpEUI, logger.FieldError, err)
		return 0, fmt.Errorf("%w: %w", errRoamingDetectionFailed, err)
	}
	if isRoaming {
		r.logger.InfoContext(ctx, bssci.LogBSSCIRoamingEndpointUplink,
			logger.FieldEpEuiSnake, payload.EpEUI, logger.FieldOwnerTenantSnake, ownerTenantID, logger.FieldServingTenantSnake, servingTenantID)
	}
	return ownerTenantID, nil
}
