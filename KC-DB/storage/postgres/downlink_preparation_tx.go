package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jmoiron/sqlx"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// DownlinkPreparation is what one transaction does to prepare a command for a base station. The endpoint row is
// locked first, the queue row second, in every transaction that does either.
type DownlinkPreparation struct {
	tx       *Transaction
	counters *ApplicationKeyCounterRepository
	sources  *CommandSourceRepository
	attempts *DownlinkAttemptRepository
	queue    *DownlinkReservations
}

// DownlinkPreparation returns the preparation operations of this transaction.
func (t *Transaction) DownlinkPreparation() *DownlinkPreparation {
	return &DownlinkPreparation{
		tx:       t,
		counters: NewApplicationKeyCounterRepository(t.tx),
		sources:  NewCommandSourceRepository(t.tx),
		attempts: NewDownlinkAttemptRepository(t.tx),
		queue:    &DownlinkReservations{db: t.tx, clock: t.db.clock},
	}
}

// LockEndpoint locks the endpoint's row and returns the endpoint as it stands under the lock.
func (p *DownlinkPreparation) LockEndpoint(ctx context.Context, tenantID int64, epEUI []byte) (*models.EndPoint, error) {
	endpoints := p.tx.EndPoints()
	found, err := endpoints.GetByEUI(ctx, tenantID, epEUI)
	if err != nil {
		return nil, err
	}
	if _, err := (&EndPointRepository{db: p.tx.tx, cipher: p.tx.db.cipher}).LockSetup(ctx, tenantID, found.ID); err != nil {
		return nil, err
	}
	return endpoints.GetByID(ctx, found.ID, tenantID)
}

// HasActiveSession tells whether the endpoint attached over the air and has not detached.
func (p *DownlinkPreparation) HasActiveSession(ctx context.Context, endpointID int64) (bool, error) {
	session, err := p.tx.EndPointSessions().GetActive(ctx, itoa(endpointID))
	if err != nil {
		return false, ignoreNotFound(err)
	}
	return session != nil, nil
}

// ForwardKey returns the forward secret key chain the endpoint has reached, nil when it has none.
func (p *DownlinkPreparation) ForwardKey(ctx context.Context, tenantID, endpointID int64) (*models.ApplicationSessionKey, error) {
	key, err := p.tx.ApplicationSessionKeys().Get(ctx, tenantID, endpointID)
	return key, ignoreNotFound(err)
}

// CommandSource returns who protects the endpoint's commands under the key, nil when none was recorded.
func (p *DownlinkPreparation) CommandSource(
	ctx context.Context, tenantID, endpointID int64, fingerprint models.KeyFingerprint,
) (*models.CommandSource, error) {
	source, err := p.sources.Get(ctx, tenantID, endpointID, fingerprint)
	return source, ignoreNotFound(err)
}

// PendingDownlinks locks the endpoint's first pending commands in queue order; storage.ErrNotFound when it has none.
func (p *DownlinkPreparation) PendingDownlinks(ctx context.Context, tenantID int64, epEUI []byte, limit int) ([]*storage.DownlinkMessage, error) {
	return p.queue.LockPendingDownlinks(ctx, tenantID, epEUI, limit)
}

// ReserveDownlink reserves the command the lock returned for the station.
func (p *DownlinkPreparation) ReserveDownlink(ctx context.Context, dl *storage.DownlinkMessage, tenantID int64, bsEUI uint64) error {
	return p.queue.ReserveLockedDownlink(ctx, dl, tenantID, bsEUI)
}

// HoldDownlink names why a pending command waits; an empty reason lifts it.
func (p *DownlinkPreparation) HoldDownlink(ctx context.Context, tenantID, queID int64, reason models.HoldReason) error {
	return p.queue.SetHold(ctx, tenantID, queID, reason)
}

// ReserveApplicationCounter gives out the next downlink number under the key.
func (p *DownlinkPreparation) ReserveApplicationCounter(ctx context.Context, fingerprint models.KeyFingerprint) (uint32, error) {
	number, _, err := p.counters.Reserve(ctx, fingerprint, models.CounterDownlink)
	return number, err
}

// RequireNewKey marks the endpoint's application key as used up.
func (p *DownlinkPreparation) RequireNewKey(ctx context.Context, tenantID, endpointID int64) error {
	return p.counters.RequireNewKey(ctx, tenantID, endpointID)
}

// InsertAttempt records the attempt with its final bytes.
func (p *DownlinkPreparation) InsertAttempt(ctx context.Context, attempt *models.DownlinkAttempt) error {
	return p.attempts.Insert(ctx, attempt)
}

const sqlReadingFacts = `
	SELECT t.setup_number, t.session_number, t.packet_cnt, m.rx_time, COALESCE(m.mode, '') AS mode
	FROM uplink_transmissions t JOIN messages m ON m.id = t.reading_id
	WHERE t.reading_id = $1::uuid AND t.tenant_id = $2 AND t.is_accepted`

// Reading returns the facts of an accepted reading; storage.ErrNotFound when the tenant has none, so a rejected or
// unresolved reading opens no window.
func (p *DownlinkPreparation) Reading(ctx context.Context, tenantID int64, readingID string) (*models.ReadingFacts, error) {
	return readReadingFacts(ctx, p.tx.tx, tenantID, readingID)
}

func readReadingFacts(ctx context.Context, db sqlx.ExtContext, tenantID int64, readingID string) (*models.ReadingFacts, error) {
	facts := &models.ReadingFacts{}
	err := sqlx.GetContext(ctx, db, facts, sqlReadingFacts, readingID, tenantID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, storage.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapReadReadingFacts, err)
	}
	return facts, nil
}
