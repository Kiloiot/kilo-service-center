package bssciservices

import (
	"context"

	pkgblueprint "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// recheckAndArrive checks the copy again, once, with the definition its open transmission is pinned to, and stores it.
func (c *ReadingCollector) recheckAndArrive(ctx context.Context, payload *bssci.UplinkPayload, endpoint *models.EndPoint,
	key models.TransmissionKey, received *models.UplinkCopy, pinned *models.DefinitionSnapshot,
) (*models.ArrivalResult, error) {
	received.Check, received.ApplicationCounter, received.ApplicationKeyCheck, received.ProvenJoinID = models.CheckUnsigned, nil, nil, nil
	received.Key, received.DecodedExact = key, ""
	received.Message.DecodeStatus, received.Message.DecodedPayload, received.Message.DecodeErrorCode = pkgblueprint.DecodeStatusSkipped, nil, ""
	if pinned != nil {
		if _, err := c.checkUnder(ctx, payload, endpoint, key, received, pinned); err != nil {
			return nil, err
		}
	}
	arrived, err := c.store.Arrive(ctx, received, pinned)
	if err == nil && arrived.Kind == models.ArrivalRecheck {
		return nil, errRecheckNotSettled
	}
	return arrived, err
}
