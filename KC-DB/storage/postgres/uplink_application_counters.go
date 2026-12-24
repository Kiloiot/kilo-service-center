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

const (
	sqlReadUplinkKeyCounter = `
		SELECT last_number, status FROM application_key_counters WHERE key_fingerprint = $1 AND direction = 'uplink'`
	sqlRaiseUplinkKeyCounter = `
		INSERT INTO application_key_counters (key_fingerprint, direction, last_number, status)
		VALUES ($1, 'uplink', $2, 'open')
		ON CONFLICT (key_fingerprint, direction) DO UPDATE
		SET last_number = GREATEST(application_key_counters.last_number, EXCLUDED.last_number), updated_at = NOW()`
)

// CounterFingerprinter names the counter of an application key of one endpoint from the key's check value.
type CounterFingerprinter func(keyCheck []byte, epEUI uint64) []byte

// UseCounterFingerprint sets how the counter of an application key is named; without it a protected reading cannot be settled.
func (s *UplinkTransmissionStore) UseCounterFingerprint(fingerprint CounterFingerprinter) {
	s.fingerprint = fingerprint
}

func (s *UplinkTransmissionStore) keyFingerprint(keyCheck []byte, eui models.EUI) ([]byte, error) {
	if s.fingerprint == nil {
		return nil, storage.ErrNoKeyFingerprint
	}
	return s.fingerprint(keyCheck, eui.ToUint64()), nil
}

// loadApplicationCounters reads the application counter of each key the copies carry, under the endpoint lock; the
// row belongs to the key, so it outlives the endpoint.
func (s *UplinkTransmissionStore) loadApplicationCounters(ctx context.Context, tx *sqlx.Tx, input *models.SettlementInput) error {
	seen := map[string]bool{}
	for _, candidate := range input.Candidates {
		check := candidate.ApplicationKeyCheck
		if len(check) == 0 || seen[string(check)] {
			continue
		}
		seen[string(check)] = true
		fingerprint, err := s.keyFingerprint(check, input.Transmission.EpEUI)
		if err != nil {
			return err
		}
		var last int64
		var status models.KeyCounterStatus
		switch err := tx.QueryRowxContext(ctx, sqlReadUplinkKeyCounter, fingerprint).Scan(&last, &status); {
		case errors.Is(err, sql.ErrNoRows):
			input.Applications = append(input.Applications, models.CounterState{KeyCheck: check, History: models.CounterHistoryEmpty})
		case err != nil:
			return fmt.Errorf("%s: %w", errWrapReadCounterState, err)
		case status == models.KeyCounterUnproven:
			input.Applications = append(input.Applications, models.CounterState{KeyCheck: check, History: models.CounterHistoryUnknown})
		default:
			input.Applications = append(input.Applications, models.CounterState{KeyCheck: check, History: models.CounterHistoryKnown, Highest: &last})
		}
	}
	return nil
}

func (s *UplinkTransmissionStore) raiseApplicationCounter(ctx context.Context, tx *sqlx.Tx, input *models.SettlementInput, use models.CounterUse) error {
	fingerprint, err := s.keyFingerprint(use.KeyCheck, input.Transmission.EpEUI)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, sqlRaiseUplinkKeyCounter, fingerprint, int64(use.Counter)); err != nil {
		return fmt.Errorf("%s: %w", errWrapWriteCounterState, err)
	}
	return nil
}
