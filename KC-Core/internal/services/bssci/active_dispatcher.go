package bssciservices

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
)

// CommandPreparation prepares the next command of an endpoint for a station.
type CommandPreparation interface {
	Prepare(ctx context.Context, req PrepareRequest) (*PreparedCommand, error)
}

// AttemptLifecycle moves an attempt along; a state it is not in is left alone and reported false.
type AttemptLifecycle interface {
	HandOver(ctx context.Context, tenantID, id int64, bsEUI []byte, stationSessionID int64) (bool, error)
	GiveUp(ctx context.Context, tenantID, id int64, from models.AttemptStatus) (bool, error)
	RecordOperation(ctx context.Context, tenantID, id, operationID int64) error
}

// SendDLQueueOpFunc matches Server.SendDLDataQueueOp: SendDLQueueFunc that also names the operation.
type SendDLQueueOpFunc func(sessionID string, epEUI uint64, payloads [][]byte, queID int64,
	priority float32, cntDepend bool, packetCnt []int64, format uint8,
	responseExp, responsePrio, dlWindReq, expOnly bool, tenantID int64,
	orgID *uuid.UUID, dlRxStatQry bool) (int64, error)

// activeDispatcher sends the commands of endpoints on the new rules: each is sealed and numbered in one
// transaction, its bytes are stored before the first write, and a write that cannot be proven leaves its
// attempt uncertain, never a second attempt elsewhere.
type activeDispatcher struct {
	logger   logger.Logger
	prepare  CommandPreparation
	attempts AttemptLifecycle
	queue    DownlinkConfirmer
	windows  DownlinkWindowClaimer
	send     SendDLQueueOpFunc
	clock    clock.Clock
}

var _ bssci.DownlinkDispatcher = (*activeDispatcher)(nil)

// NewActiveDispatcher creates the dispatcher of endpoints on the new rules.
func NewActiveDispatcher(
	log logger.Logger, prepare CommandPreparation, attempts AttemptLifecycle, queue DownlinkConfirmer,
	windows DownlinkWindowClaimer, send SendDLQueueOpFunc, clk clock.Clock,
) (bssci.DownlinkDispatcher, error) {
	switch {
	case log == nil:
		return nil, ErrNilDispatcherLogger
	case prepare == nil:
		return nil, ErrNilCommandPreparation
	case attempts == nil:
		return nil, ErrNilAttemptLifecycle
	case queue == nil:
		return nil, ErrNilDownlinkConfirmer
	case windows == nil:
		return nil, ErrNilDownlinkWindowClaimer
	case send == nil:
		return nil, ErrNilDownlinkSendFunc
	case clk == nil:
		return nil, ErrNilDispatcherClock
	}
	return &activeDispatcher{logger: log, prepare: prepare, attempts: attempts, queue: queue, windows: windows, send: send, clock: clk}, nil
}

// DispatchIfAvailable fills the window of a reading with the endpoint's first waiting command, or with the
// next command of an application counter, when it can be proven to reach the endpoint.
func (d *activeDispatcher) DispatchIfAvailable(
	ctx context.Context, ownerTenantID int64, session *bssci.Session, epEUI uint64, messageID string, _ bool,
) (bool, error) {
	if ownerTenantID == 0 {
		d.logger.WarnContext(ctx, bssci.LogDispatcherNoTenant, logger.FieldEpEui, epEUI)
		return false, nil
	}
	if !session.Bidirectional {
		d.logger.DebugContext(ctx, bssci.LogDispatcherStationNotBidirectional,
			logger.FieldEpEui, epEUI, logger.FieldBsEui, session.BaseStationEUI)
		return false, nil
	}
	claimed, err := d.windows.ClaimDownlinkWindow(ctx, ownerTenantID, messageID)
	if err != nil {
		d.logger.ErrorContext(ctx, bssci.LogDispatcherWindowClaimFailed, logger.FieldEpEui, epEUI, logger.FieldError, err)
		return false, nil
	}
	if !claimed {
		d.logger.DebugContext(ctx, bssci.LogDispatcherWindowAlreadyClaimed,
			logger.FieldEpEui, epEUI, logger.FieldBsEui, session.BaseStationEUI)
		return false, nil
	}
	dispatched, uncertain, err := d.dispatch(ctx, ownerTenantID, session, epEUI, messageID)
	// A write that may be on the wire keeps the window: a second command could land in it.
	if !dispatched && !uncertain {
		if releaseErr := d.windows.ReleaseDownlinkWindow(ctx, ownerTenantID, messageID); releaseErr != nil {
			d.logger.ErrorContext(ctx, bssci.LogDispatcherWindowReleaseFailed,
				logger.FieldEpEui, epEUI, logger.FieldError, releaseErr)
		}
	}
	return dispatched, err
}

// DispatchQueue sends nothing: a command on the new rules goes out in a window, sealed under that window's number.
func (d *activeDispatcher) DispatchQueue(
	ctx context.Context, _ int64, _ uuid.UUID, _ *bssci.Session, queueID, epEUI uint64,
) (bool, error) {
	d.logger.DebugContext(ctx, bssci.LogDispatcherNoPending, logger.FieldEpEui, epEUI, logger.FieldQueID, queueID)
	return false, nil
}

func (d *activeDispatcher) dispatch(
	ctx context.Context, tenantID int64, session *bssci.Session, epEUI uint64, messageID string,
) (dispatched, uncertain bool, err error) {
	req := PrepareRequest{TenantID: tenantID, EpEUI: epEUI, StationID: session.BaseStationEUI, StationSessionID: session.DbSessionID, ReadingID: messageID}
	if sample, known := session.ClockSample(); known {
		req.Clock = &sample
	}
	prepared, err := d.prepare.Prepare(ctx, req)
	if err != nil {
		d.logger.ErrorContext(ctx, LogCommandPrepareFailed, logger.FieldEpEui, epEUI, logger.FieldError, err)
		return false, false, nil
	}
	if prepared == nil {
		return false, false, nil
	}
	return d.deliver(ctx, tenantID, session, epEUI, prepared)
}

// deliver records the handover, makes the last check of the time and writes. A command is given up, back to
// pending, only while it is provable that nothing reached the station; every failure of a write that has an
// operation leaves the attempt uncertain.
func (d *activeDispatcher) deliver(
	ctx context.Context, tenantID int64, session *bssci.Session, epEUI uint64, prepared *PreparedCommand,
) (dispatched, uncertain bool, err error) {
	attempt, dl := prepared.Attempt, prepared.Downlink
	moved, err := d.attempts.HandOver(ctx, tenantID, attempt.ID, mioty.EUI64Bytes(session.BaseStationEUI), session.DbSessionID)
	if err != nil {
		d.logger.ErrorContext(ctx, LogCommandHandoverFailed, logger.FieldQueID, dl.QueID, logger.FieldError, err)
		return false, false, err
	}
	if !moved {
		d.logger.WarnContext(ctx, LogCommandEndpointChanged, logger.FieldQueID, dl.QueID, logger.FieldEpEui, epEUI)
		return false, false, d.giveUp(ctx, tenantID, prepared, models.AttemptPrepared)
	}
	// The time is read after the handover: it can wait for a lock, and a missed window is worth nothing.
	if latest := attempt.LatestHandoverAt; latest != nil && d.clock.Now().After(*latest) {
		d.logger.WarnContext(ctx, LogCommandWindowMissed, logger.FieldQueID, dl.QueID, logger.FieldEpEui, epEUI)
		return false, false, d.giveUp(ctx, tenantID, prepared, models.AttemptHandedOver)
	}
	opID, err := d.send(session.ID, epEUI, [][]byte{attempt.Payload}, dl.QueID, dl.Priority,
		prepared.cntDepend(), prepared.packetCnt(), dl.Format, dl.ResponseExp, dl.ResponsePrio, dl.DlWindReq, dl.ExpOnly,
		tenantID, dl.OrganizationID, dl.DlRxStatQry)
	if opID == 0 && err != nil {
		d.logger.ErrorContext(ctx, LogCommandNotWritten, logger.FieldQueID, dl.QueID, logger.FieldEpEui, epEUI, logger.FieldError, err)
		return false, false, errors.Join(err, d.giveUp(ctx, tenantID, prepared, models.AttemptHandedOver))
	}
	if opID != 0 {
		if recordErr := d.attempts.RecordOperation(ctx, tenantID, attempt.ID, opID); recordErr != nil {
			d.logger.ErrorContext(ctx, LogCommandOperationNotRecorded, logger.FieldQueID, dl.QueID, logger.FieldError, recordErr)
		}
	}
	if err != nil {
		d.logger.ErrorContext(ctx, LogCommandWriteUncertain, logger.FieldQueID, dl.QueID, logger.FieldEpEui, epEUI, logger.FieldError, err)
		return false, true, err
	}
	d.confirmQueued(ctx, tenantID, session.BaseStationEUI, dl.QueID, dl.OrganizationID)
	return true, false, nil
}

// giveUp ends an attempt that never reached the station; only the call that ends it frees its command.
func (d *activeDispatcher) giveUp(ctx context.Context, tenantID int64, prepared *PreparedCommand, from models.AttemptStatus) error {
	_, err := d.attempts.GiveUp(ctx, tenantID, prepared.Attempt.ID, from)
	return err
}

func (d *activeDispatcher) confirmQueued(ctx context.Context, tenantID int64, bsEUI uint64, queID int64, orgID *uuid.UUID) {
	err := d.queue.MarkReservedAsQueued(ctx, uint64(queID), tenantID, bsEUI, d.clock.Now().UnixNano(), nil, orgID) //nolint:gosec // G115: QueID is a positive sequence value
	if err != nil && !errors.Is(err, context.Canceled) {
		d.logger.ErrorContext(ctx, bssci.LogDispatcherMarkSentFailed, logger.FieldQueID, queID, logger.FieldError, err)
	}
}

// cntDepend tells the station to send the data only in a window whose telegram carries the number it is sealed under.
func (p *PreparedCommand) cntDepend() bool {
	return p.Counted && *p.Attempt.CounterKind == models.PacketCounterNetwork || p.plainCounted()
}

func (p *PreparedCommand) packetCnt() []int64 {
	switch {
	case p.Counted && *p.Attempt.CounterKind == models.PacketCounterNetwork:
		return []int64{*p.Attempt.Counter}
	case p.plainCounted():
		return p.Downlink.PacketCntArray
	}
	return nil
}

func (p *PreparedCommand) plainCounted() bool { return !p.Counted && p.Downlink.CntDepend }
