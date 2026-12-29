package bssciservices

import (
	"context"
	"encoding/binary"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// hydrateDLRX attaches the downlink reception metrics reported since the endpoint was last heard to each base station reception.
func hydrateDLRX(ctx context.Context, reader DLRXStatusReader, log logger.Logger, msg *mioty.ULDataMessage) {
	if len(msg.BaseStations) == 0 || reader == nil {
		return
	}
	bsEuis := make([][]byte, 0, len(msg.BaseStations))
	for _, bs := range msg.BaseStations {
		b := make([]byte, 8)
		binary.BigEndian.PutUint64(b, bs.BsEui)
		bsEuis = append(bsEuis, b)
	}
	epEui := make([]byte, 8)
	binary.BigEndian.PutUint64(epEui, msg.EpEui)
	statuses, err := reader.GetDLRXStatusSinceLastHeard(ctx, msg.TenantID, epEui, bsEuis)
	if err != nil {
		log.WarnContext(ctx, bssci.LogBSSCIFailedToFetchDLRXStatus, logger.FieldEpEuiSnake, msg.EpEui, logger.FieldError, err)
		return
	}
	byStation := make(map[uint64]*mioty.DLRXStatus, len(statuses))
	for _, status := range statuses {
		if len(status.BsEui) >= 8 {
			byStation[binary.BigEndian.Uint64(status.BsEui)] = status
		}
	}
	for i := range msg.BaseStations {
		if status, ok := byStation[msg.BaseStations[i].BsEui]; ok {
			snr, rssi := status.DlRxSnr, status.DlRxRssi
			msg.BaseStations[i].DlRxSnr, msg.BaseStations[i].DlRxRssi = &snr, &rssi
		}
	}
}
