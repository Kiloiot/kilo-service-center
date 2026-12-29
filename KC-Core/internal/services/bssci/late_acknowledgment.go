package bssciservices

import (
	"context"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// KeptAcknowledgments matches the acknowledgment a reading kept to the command whose result arrived, in its window.
type KeptAcknowledgments interface {
	AcknowledgePending(ctx context.Context, tenantID int64, epEUI uint64, downlinkPacketCnt int64) (*models.DownlinkAcknowledged, error)
}

// LateAcknowledging completes the acknowledgment of a reading that was decided before the station reported the
// command it acknowledges as sent. The result is recorded first and stands whatever the match finds.
type LateAcknowledging struct {
	DownlinkOutcomeWriter
	kept   KeptAcknowledgments
	logger logger.Logger
}

// NewLateAcknowledging wraps the writer of command results.
func NewLateAcknowledging(results DownlinkOutcomeWriter, kept KeptAcknowledgments, log logger.Logger) (*LateAcknowledging, error) {
	switch {
	case results == nil:
		return nil, ErrNilDownlinkWriter
	case kept == nil:
		return nil, errNilKeptAcknowledgments
	case log == nil:
		return nil, ErrNilDownlinkServiceLogger
	}
	return &LateAcknowledging{DownlinkOutcomeWriter: results, kept: kept, logger: log}, nil
}

// UpdateDownlinkResult records the result; a first "sent" with its window then completes the acknowledgment a reading kept.
func (l *LateAcknowledging) UpdateDownlinkResult(ctx context.Context, tenantID int64, bsEUI uint64, result *mioty.DLDataResult) (*storage.DownlinkMessage, error) {
	downlink, err := l.DownlinkOutcomeWriter.UpdateDownlinkResult(ctx, tenantID, bsEUI, result)
	if err != nil || result.Result != mioty.DLDataResultSent || result.PacketCnt == nil {
		return downlink, err
	}
	window := int64(*result.PacketCnt)
	acknowledged, matchErr := l.kept.AcknowledgePending(ctx, tenantID, result.EpEui, window)
	switch {
	case matchErr != nil:
		l.logger.ErrorContext(ctx, bssci.LogBSSCIKeptAcknowledgmentFailed, logger.FieldEpEui, result.EpEui, logger.FieldPacketCnt, window, logger.FieldError, matchErr)
	case acknowledged != nil:
		l.logger.InfoContext(ctx, bssci.LogBSSCIKeptAcknowledgmentMatched, logger.FieldEpEui, result.EpEui, logger.FieldPacketCnt, window, logger.FieldQueID, acknowledged.QueID)
	}
	return downlink, nil
}
