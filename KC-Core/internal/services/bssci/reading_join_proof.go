package bssciservices

import (
	"context"
	"encoding/json"
	"fmt"

	bpdecoder "github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/bssci/blueprint"
	pkgblueprint "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// ReservedJoins reads the join an endpoint has reserved but a station has not confirmed.
type ReservedJoins interface {
	ReservedJoin(ctx context.Context, tenantID, endpointID int64) (*models.PendingJoin, error)
}

// checkRun is everything one check of a copy needs besides the keys.
type checkRun struct {
	definition  *models.Blueprint
	calibration map[string]interface{}
	payload     *bssci.UplinkPayload
	key         models.TransmissionKey
}

func (r checkRun) check(ctx context.Context, checker ReadingChecker) (*bpdecoder.ReadingCheck, error) {
	format := uint8(0)
	if r.payload.Format != nil {
		format = *r.payload.Format
	}
	return checker.Check(ctx, r.definition, r.payload.UserData, format, r.calibration, &pkgblueprint.Uplink{
		TenantID: r.key.TenantID, EndpointID: r.key.EndpointID, EpEUI: r.payload.EpEUI, PacketCnt: r.payload.PacketCnt, RxTime: r.payload.RxTime,
	})
}

// WithJoinProof lets a copy whose signature fails under the present session be checked under the join its endpoint has
// reserved; checker opens it with the keys that join will leave.
func (c *ReadingCollector) WithJoinProof(joins ReservedJoins, checker ReadingChecker) *ReadingCollector {
	c.joins, c.joinChecker = joins, checker
	return c
}

// proveJoin checks a protected copy a second time under the reserved join of its endpoint when the present session does
// not verify it. A copy that verifies there belongs to the session the join opens; nothing is written about the join here.
func (c *ReadingCollector) proveJoin(ctx context.Context, run checkRun, endpoint *models.EndPoint, received *models.UplinkCopy) error {
	if c.joins == nil || (received.Check != models.CheckInvalidSignature && received.Check != models.CheckUnreadable) {
		return nil
	}
	join, err := c.joins.ReservedJoin(ctx, endpoint.TenantID, endpoint.ID)
	if err != nil || join == nil {
		return err
	}
	var record bssci.AttachSessionRecord
	if err := json.Unmarshal(join.AttachRecord, &record); err != nil {
		return fmt.Errorf("%w: %w", errDecodeJoinRecord, err)
	}
	checked, err := run.check(withJoinProof(ctx, joinProof{record: record}), c.joinChecker)
	if err != nil || checked.Status != models.CheckValidSignature {
		return err
	}
	c.apply(received.Message, received, checked)
	received.ProvenJoinID = &join.ID
	received.Key.SessionNumber = endpoint.SessionNumber + 1
	return nil
}
