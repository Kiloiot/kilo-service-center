package devicereport

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// catalog answers the questions the blueprint resolver asks of the store, from the export alone.
type catalog struct {
	snapshot *Snapshot
}

func newCatalog(snapshot *Snapshot) *catalog { return &catalog{snapshot: snapshot} }

func (c *catalog) visibleTo(tenantID int64) []Blueprint {
	var visible []Blueprint
	for _, bp := range c.snapshot.Blueprints {
		if bp.IsSystem || (bp.TenantID != nil && *bp.TenantID == tenantID) {
			visible = append(visible, bp)
		}
	}
	slices.SortStableFunc(visible, func(a, b Blueprint) int { return rank(a, b, tenantID) })
	return visible
}

// rank orders the way the store does: own company first, defaults first, newest first.
func rank(a, b Blueprint, tenantID int64) int {
	own := func(bp Blueprint) bool { return bp.TenantID != nil && *bp.TenantID == tenantID }
	switch {
	case own(a) != own(b):
		if own(a) {
			return -1
		}
		return 1
	case a.IsDefault != b.IsDefault:
		if a.IsDefault {
			return -1
		}
		return 1
	}
	return b.CreatedAt.Compare(a.CreatedAt)
}

func (c *catalog) GetByTypeEUI(_ context.Context, tenantID int64, typeEUI []byte) (*models.Blueprint, error) {
	for _, bp := range c.visibleTo(tenantID) {
		if bp.TypeEUI == hex.EncodeToString(typeEUI) {
			return toModel(bp)
		}
	}
	return nil, storage.ErrNotFound
}

func (c *catalog) GetDefaultForModel(_ context.Context, tenantID int64, deviceModelID uuid.UUID) (*models.Blueprint, error) {
	if !c.snapshot.Models[deviceModelID] {
		return nil, fmt.Errorf(errFmtModelMissing, ErrExportIncomplete, deviceModelID)
	}
	for _, bp := range c.visibleTo(tenantID) {
		if bp.DeviceModelID == deviceModelID && bp.IsDefault {
			return toModel(bp)
		}
	}
	return nil, storage.ErrNotFound
}

// IsSnapshotOnly reads the company's switch; a company missing from the export is an incomplete export.
func (c *catalog) IsSnapshotOnly(_ context.Context, tenantID int64) (bool, error) {
	tenant, found := c.snapshot.Tenants[tenantID]
	if !found {
		return false, fmt.Errorf(errFmtTenantMissing, ErrExportIncomplete, tenantID)
	}
	return tenant.SnapshotOnly != nil && *tenant.SnapshotOnly, nil
}

func toModel(bp Blueprint) (*models.Blueprint, error) {
	typeEUI, err := hex.DecodeString(bp.TypeEUI)
	if err != nil {
		return nil, fmt.Errorf(errFmtLineMalformed, ErrExportMalformed, 0, err)
	}
	return &models.Blueprint{
		ID: bp.ID, DeviceModelID: bp.DeviceModelID, TenantID: bp.TenantID, IsSystem: bp.IsSystem, Version: bp.Version,
		TypeEUI: typeEUI, SpecJSON: bytes.Clone(bp.Spec), IsDefault: bp.IsDefault, CreatedAt: bp.CreatedAt,
	}, nil
}
