package bssciservices

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// ReadingSettler decides the next due transmission and reports it once committed.
type ReadingSettler interface {
	SettleNext(ctx context.Context, settlement models.Settlement, ackChannels []models.DeliveryChannel) (*models.SettledTransmission, error)
	DeleteDecided(ctx context.Context) (int64, error)
	MatchKeptAcknowledgments(ctx context.Context, limit int) (int, error)
}

var errReadingWorkerNoSink = errors.New("reading worker: no sink for decided readings")

// readingCleanupInterval is how often the worker removes transmissions decided longer ago than the retention.
const readingCleanupInterval = time.Hour

// keptAcknowledgmentInterval is how often the worker matches the acknowledgments kept with readings whose command result arrived unnoticed.
const keptAcknowledgmentInterval = 30 * time.Second

// readingHandOverSize bounds the readings waiting to be offered to a station; a full hand-over drops the offer, and the command waits for the next window.
const readingHandOverSize = 256

// ReadingWorker decides transmissions as their collection time ends; several
// workers may run, each deciding a different transmission.
type ReadingWorker struct {
	store       ReadingSettler
	settlement  models.Settlement
	ackChannels []models.DeliveryChannel
	sink        bssci.ReadingDecisionSink
	decided     chan bssci.DecidedReading
	interval    time.Duration
	logger      logger.Logger
}

// NewReadingWorker creates the worker; sink is told about every accepted reading and about every join a reading proved.
func NewReadingWorker(store ReadingSettler, settlement models.Settlement, ackChannels []models.DeliveryChannel, sink bssci.ReadingDecisionSink,
	interval time.Duration, log logger.Logger,
) (*ReadingWorker, error) {
	if sink == nil {
		return nil, errReadingWorkerNoSink
	}
	return &ReadingWorker{store: store, settlement: settlement, ackChannels: ackChannels, sink: sink, decided: make(chan bssci.DecidedReading, readingHandOverSize), interval: interval, logger: log}, nil
}

// Start runs the worker in the background and returns the function that stops it.
func (w *ReadingWorker) Start(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var running sync.WaitGroup
	running.Go(func() { w.Run(ctx) })
	running.Go(func() { w.RunCleanup(ctx) })
	running.Go(func() { w.RunAcknowledgmentSweep(ctx) })
	running.Go(func() { w.deliverDecided(ctx) })
	return func() {
		cancel()
		running.Wait()
	}
}

// Run decides due transmissions until ctx ends.
func (w *ReadingWorker) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if w.settleOne(ctx) {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(w.interval):
		}
	}
}

// RunCleanup removes decided transmissions on its own timer, a batch at a time, until ctx ends.
func (w *ReadingWorker) RunCleanup(ctx context.Context) {
	cleanup := time.NewTicker(readingCleanupInterval)
	defer cleanup.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-cleanup.C:
			w.deleteDecided(ctx)
		}
	}
}

// RunAcknowledgmentSweep matches the kept acknowledgments on its own timer until ctx ends.
func (w *ReadingWorker) RunAcknowledgmentSweep(ctx context.Context) {
	sweep := time.NewTicker(keptAcknowledgmentInterval)
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-sweep.C:
			w.matchKeptAcknowledgments(ctx)
		}
	}
}

func (w *ReadingWorker) matchKeptAcknowledgments(ctx context.Context) {
	matched, err := w.store.MatchKeptAcknowledgments(ctx, models.KeptAcknowledgmentBatch)
	switch {
	case err != nil:
		w.logger.ErrorContext(ctx, bssci.LogBSSCIFailedToMatchKeptAcknowledgments, logger.FieldError, err)
	case matched > 0:
		w.logger.InfoContext(ctx, bssci.LogBSSCIKeptAcknowledgmentsMatched, logger.FieldCount, matched)
	}
}

func (w *ReadingWorker) deleteDecided(ctx context.Context) {
	for ctx.Err() == nil {
		removed, err := w.store.DeleteDecided(ctx)
		if err != nil {
			w.logger.ErrorContext(ctx, bssci.LogBSSCIFailedToDeleteDecidedTransmissions, logger.FieldError, err)
			return
		}
		if removed < int64(models.DecidedCleanupBatch) {
			return
		}
	}
}

// deliverDecided hands decided readings to the sink apart from the decision loop, so a slow station never holds up a decision.
func (w *ReadingWorker) deliverDecided(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case reading := <-w.decided:
			w.sink.ReadingDecided(ctx, reading)
		}
	}
}

// settleOne decides one transmission and reports whether it found one.
func (w *ReadingWorker) settleOne(ctx context.Context) bool {
	settled, err := w.store.SettleNext(ctx, w.settlement, w.ackChannels)
	if err != nil {
		w.logger.ErrorContext(ctx, bssci.LogBSSCIFailedToSettleTransmission, logger.FieldError, err)
		return false
	}
	if settled == nil {
		return false
	}
	w.report(ctx, settled)
	return true
}

func (w *ReadingWorker) report(ctx context.Context, settled *models.SettledTransmission) {
	if settled.Message == nil {
		return
	}
	reading := bssci.DecidedReading{
		OwnerTenantID: settled.Message.TenantID, EpEUI: settled.Message.EpEui, ReadingID: settled.Message.ID,
		StationSessionID: settled.StationSessionID, DlOpen: settled.Message.DlOpen, ResponseExp: settled.Message.ResponseExp,
	}
	if settled.JoinCompleted != nil {
		reading.Join = &bssci.ProvedJoin{
			EndpointID: settled.Transmission.EndpointID, AttachCnt: settled.JoinCompleted.AttachCnt, RxTime: settled.Message.RxTime,
			CarriedBy: settled.JoinCompleted.BaseStationSessionID,
		}
	}
	if settled.Message.OrgUUID != nil {
		org, err := uuid.Parse(*settled.Message.OrgUUID)
		if err != nil {
			w.logger.WarnContext(ctx, bssci.LogBSSCIDecidedReadingOrganizationInvalid, logger.FieldMessageID, reading.ReadingID, logger.FieldError, err)
		}
		reading.OwnerOrgUUID = org
	}
	select {
	case w.decided <- reading:
	default:
		w.logger.WarnContext(ctx, bssci.LogBSSCIDecidedReadingHandOverFull, logger.FieldMessageID, reading.ReadingID)
	}
}
