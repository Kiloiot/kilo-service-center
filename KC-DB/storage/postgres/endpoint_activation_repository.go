package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jmoiron/sqlx"

	"github.com/Kiloiot/kilo-service-center/KC-DB/internal/sqlcleanup"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/keycrypto"
)

// activationBlockerQuery finds one kind of open work; its query answers
// whether tenant $1's endpoint $2 has any.
type activationBlockerQuery struct {
	blocker models.ActivationBlocker
	query   string
}

// activationBlockers lists every kind of open work that keeps an endpoint on
// its present rules. A new kind of open work is registered here and nowhere else.
var activationBlockers = []activationBlockerQuery{
	{models.ActivationBlockedByStationDownlink, `SELECT EXISTS (
		SELECT 1 FROM downlink_queue q JOIN endpoints e ON e.ep_eui = q.ep_eui AND e.tenant_id = q.tenant_id
		WHERE e.tenant_id = $1 AND e.id = $2 AND q.status IN ('reserved', 'queued', 'revoking'))`},
	{models.ActivationBlockedByOpenReading, `SELECT EXISTS (
		SELECT 1 FROM uplink_transmissions WHERE tenant_id = $1 AND endpoint_id = $2 AND status = 'open')`},
	{models.ActivationBlockedByUnknownCounters, `SELECT EXISTS (
		SELECT 1 FROM endpoints e WHERE e.tenant_id = $1 AND e.id = $2 AND e.last_seen_at IS NOT NULL AND COALESCE(e.packet_cnt, 0) = 0
		AND NOT EXISTS (SELECT 1 FROM application_packet_counters c WHERE c.endpoint_id = e.id AND c.counter_kind = 'network'))`},
	{models.ActivationBlockedByUncertainTransmission, `SELECT EXISTS (
		SELECT 1 FROM downlink_transmissions t WHERE t.tenant_id = $1 AND t.endpoint_id = $2 AND t.status = 'handed_over')`},
	{models.ActivationBlockedByMissingJoin, `SELECT EXISTS (
		SELECT 1 FROM endpoints e LEFT JOIN endpoint_activations a ON a.endpoint_id = e.id AND a.tenant_id = e.tenant_id
		WHERE e.tenant_id = $1 AND e.id = $2 AND e.ep_status = 'attached'
		AND NOT COALESCE(a.corrected_pre_attach, e.pre_attach)
		AND NOT EXISTS (SELECT 1 FROM endpoint_sessions s WHERE s.endpoint_id = e.id AND s.status = 'active' AND s.session_key IS NOT NULL))`},
}

// provenPacketNumber joins the packet number a signature of endpoint e's present session vouches for.
const provenPacketNumber = `application_packet_counters n ON n.endpoint_id = e.id AND n.counter_kind = 'network' AND n.updated_at >= COALESCE(
			(SELECT MAX(s.started_at) FROM endpoint_sessions s WHERE s.endpoint_id = e.id AND s.status = 'active'), '-infinity')`

// activationStep moves one kind of state to the new rules for tenant $1's
// endpoint $2. It runs once, in the transaction that switches the endpoint.
type activationStep struct {
	wrap      string
	statement string
}

// activationSteps run in order; a new kind of state is registered here. The
// highest packet number known is the one a signature proved in this session;
// only without one it is the highest number heard, which nobody vouches for.
var activationSteps = []activationStep{
	{errWrapCorrectPreAttach, `UPDATE endpoints e SET pre_attach = a.corrected_pre_attach
		FROM endpoint_activations a
		WHERE e.tenant_id = $1 AND e.id = $2 AND a.endpoint_id = e.id AND a.corrected_pre_attach IS NOT NULL`},
	{errWrapCopyNetworkCounter, `INSERT INTO packet_counter_states
			(tenant_id, endpoint_id, counter_kind, setup_number, session_number, key_check, history_status, highest_counter, floor_counter, updated_at)
		SELECT e.tenant_id, e.id, 'network', e.setup_number, e.session_number, '\x',
			CASE WHEN e.last_seen_at IS NULL THEN 'empty' ELSE 'known' END,
			CASE WHEN e.last_seen_at IS NULL THEN NULL ELSE COALESCE(n.counter, e.packet_cnt, 0) END,
			CASE WHEN e.last_seen_at IS NULL THEN NULL ELSE COALESCE(n.counter, e.packet_cnt, 0) END,
			CURRENT_TIMESTAMP
		FROM endpoints e
		LEFT JOIN ` + provenPacketNumber + `
		WHERE e.tenant_id = $1 AND e.id = $2
		ON CONFLICT DO NOTHING`},
	{errWrapProveSession, `UPDATE endpoints SET session_first_reading_at = COALESCE(session_first_reading_at, updated_at)
		WHERE tenant_id = $1 AND id = $2 AND session_number > 0`},
}

// sqlCommandsEverSent finds a command of the endpoint's device number that left the queue for a base station
// under the application key it has now. $3 widens it to every company that queued one for the same number.
const sqlCommandsEverSent = `
	SELECT EXISTS (
		SELECT 1 FROM downlink_queue q JOIN endpoints e ON e.id = $2 AND e.tenant_id = $1
		WHERE q.ep_eui = e.ep_eui AND ($3 OR q.tenant_id = e.tenant_id)
		  AND (q.bs_eui IS NOT NULL OR q.attempts > 0 OR q.transmitted_at IS NOT NULL OR q.acknowledged_at IS NOT NULL
		       OR q.status IN ('reserved', 'queued', 'revoking', 'transmitted', 'delivered', 'acked'))
		  AND q.updated_at >= COALESCE(e.app_key_changed_at, '-infinity'))`

// sqlUndecidedApplicationCenterCommands finds an endpoint that got commands from an application center while
// nobody decided who protects its commands.
const sqlUndecidedApplicationCenterCommands = `
	SELECT EXISTS (
		SELECT 1 FROM downlink_queue q JOIN endpoints e ON e.ep_eui = q.ep_eui AND e.tenant_id = q.tenant_id
		WHERE e.tenant_id = $1 AND e.id = $2 AND q.source_type = 'application_center')
	AND NOT EXISTS (SELECT 1 FROM command_sources WHERE tenant_id = $1 AND endpoint_id = $2)`

const (
	sqlGetActivationApproval = `
		SELECT endpoint_id, tenant_id, setup_number, session_number, corrected_pre_attach, unprotected_policy, approved_by, approved_at, activated_at
		FROM endpoint_activations WHERE tenant_id = $1 AND endpoint_id = $2`
	sqlApproveActivation = `
		INSERT INTO endpoint_activations
			(endpoint_id, tenant_id, setup_number, session_number, corrected_pre_attach, unprotected_policy, approved_by, approved_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (endpoint_id) DO UPDATE
		SET setup_number = EXCLUDED.setup_number, session_number = EXCLUDED.session_number,
		    corrected_pre_attach = EXCLUDED.corrected_pre_attach, unprotected_policy = EXCLUDED.unprotected_policy,
		    approved_by = EXCLUDED.approved_by, approved_at = EXCLUDED.approved_at`
	sqlWithdrawActivation = `DELETE FROM endpoint_activations WHERE tenant_id = $1 AND endpoint_id = $2`
	sqlRecordActivation   = `UPDATE endpoint_activations SET activated_at = $3 WHERE tenant_id = $1 AND endpoint_id = $2`
	sqlSetRulesStatus     = `UPDATE endpoints SET rules_status = $3, updated_at = $4 WHERE tenant_id = $1 AND id = $2`
)

// EndpointActivationRepository moves one endpoint at a time to the new rules.
// Every change happens under the endpoint's row lock.
type EndpointActivationRepository struct {
	db        *sqlx.DB
	endpoints *EndPointRepository
	clock     clock.Clock
	naming    KeyNaming
}

// UseKeyNaming sets how the counter of an application key is named; without it an endpoint with a recorded
// application counter, or whose commands were ever sent, cannot be switched.
func (r *EndpointActivationRepository) UseKeyNaming(naming KeyNaming) {
	r.naming = naming
}

// NewEndpointActivationRepository creates the repository.
func NewEndpointActivationRepository(db *sqlx.DB, endpoints *EndPointRepository, clk clock.Clock) *EndpointActivationRepository {
	return &EndpointActivationRepository{db: db, endpoints: endpoints, clock: clk}
}

// Approval returns what was approved for the endpoint, or storage.ErrNotFound under the previous rules.
func (r *EndpointActivationRepository) Approval(ctx context.Context, tenantID, endpointID int64) (*models.ActivationApproval, error) {
	return activationApproval(ctx, r.db, tenantID, endpointID)
}

// Blockers lists the open work that keeps the endpoint on its present rules.
func (r *EndpointActivationRepository) Blockers(ctx context.Context, tenantID, endpointID int64) ([]models.ActivationBlocker, error) {
	return openActivationWork(ctx, r.db, tenantID, endpointID)
}

const sqlStationsHoldingCommands = `
	SELECT DISTINCT q.bs_eui FROM downlink_queue q JOIN endpoints e ON e.ep_eui = q.ep_eui AND e.tenant_id = q.tenant_id
	WHERE e.tenant_id = $1 AND e.id = $2 AND q.status IN ('reserved', 'queued', 'revoking') AND q.bs_eui IS NOT NULL
	ORDER BY q.bs_eui`

// StationsHoldingCommands names the base stations, of any company, whose answer about a command of the endpoint is still open.
func (r *EndpointActivationRepository) StationsHoldingCommands(ctx context.Context, tenantID, endpointID int64) ([]models.EUI, error) {
	var stations []models.EUI
	if err := r.db.SelectContext(ctx, &stations, sqlStationsHoldingCommands, tenantID, endpointID); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapListStationsHoldingCommands, err)
	}
	return stations, nil
}

// CommandsUndecided reports whether an application center queued commands for the endpoint and nobody decided
// who protects them.
func (r *EndpointActivationRepository) CommandsUndecided(ctx context.Context, tenantID, endpointID int64) (bool, error) {
	var undecided bool
	if err := r.db.GetContext(ctx, &undecided, sqlUndecidedApplicationCenterCommands, tenantID, endpointID); err != nil {
		return false, fmt.Errorf("%s: %w", errWrapReadCommandSource, err)
	}
	return undecided, nil
}

// StartDraining records the approval and holds the endpoint's downlinks. It
// refuses an approval for another setup or session than the endpoint has now.
func (r *EndpointActivationRepository) StartDraining(ctx context.Context, approval *models.ActivationApproval) error {
	return r.underLock(ctx, approval.TenantID, approval.EndpointID, func(tx *sqlx.Tx, setup *models.EndpointSetup) error {
		if setup.RulesStatus == models.RulesActive {
			return storage.ErrEndpointActive
		}
		if !approvedFor(approval, setup) {
			return storage.ErrActivationStale
		}
		if _, err := tx.ExecContext(ctx, sqlApproveActivation, approval.EndpointID, approval.TenantID, approval.SetupNumber,
			approval.SessionNumber, approval.CorrectedPreAttach, approval.UnprotectedPolicy, approval.ApprovedBy, r.clock.Now()); err != nil {
			return fmt.Errorf("%s: %w", errWrapApproveActivation, err)
		}
		return r.setRulesStatus(ctx, tx, setup, models.RulesDraining)
	})
}

// CancelDraining returns the endpoint to the previous rules and withdraws the approval.
func (r *EndpointActivationRepository) CancelDraining(ctx context.Context, tenantID, endpointID int64) error {
	return r.underLock(ctx, tenantID, endpointID, func(tx *sqlx.Tx, setup *models.EndpointSetup) error {
		if setup.RulesStatus == models.RulesActive {
			return storage.ErrEndpointActive
		}
		if _, err := tx.ExecContext(ctx, sqlWithdrawActivation, tenantID, endpointID); err != nil {
			return fmt.Errorf("%s: %w", errWrapWithdrawActivation, err)
		}
		return r.setRulesStatus(ctx, tx, setup, models.RulesPrevious)
	})
}

// Activate moves a drained endpoint to the new rules together with its
// approved correction, or changes nothing and returns the work still open. An
// endpoint that follows the new rules already is left as it is.
func (r *EndpointActivationRepository) Activate(ctx context.Context, tenantID, endpointID int64) ([]models.ActivationBlocker, error) {
	var open []models.ActivationBlocker
	err := r.underLock(ctx, tenantID, endpointID, func(tx *sqlx.Tx, setup *models.EndpointSetup) error {
		if setup.RulesStatus == models.RulesActive {
			return nil
		}
		if setup.RulesStatus != models.RulesDraining {
			return storage.ErrEndpointNotDraining
		}
		approval, err := activationApproval(ctx, tx, tenantID, endpointID)
		if err != nil {
			return err
		}
		if !approvedFor(approval, setup) {
			return storage.ErrActivationStale
		}
		if open, err = openActivationWork(ctx, tx, tenantID, endpointID); err != nil || len(open) > 0 {
			return err
		}
		for _, step := range activationSteps {
			if _, err := tx.ExecContext(ctx, step.statement, tenantID, endpointID); err != nil {
				return fmt.Errorf("%s: %w", step.wrap, err)
			}
		}
		if err := r.carryUplinkCounter(ctx, tx, setup); err != nil {
			return err
		}
		if err := r.startDownlinkCounter(ctx, tx, setup); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, sqlRecordActivation, tenantID, endpointID, r.clock.Now()); err != nil {
			return fmt.Errorf("%s: %w", errWrapRecordActivation, err)
		}
		return r.setRulesStatus(ctx, tx, setup, models.RulesActive)
	})
	return open, err
}

const sqlOldApplicationCounter = `
	SELECT key_check, counter FROM application_packet_counters WHERE tenant_id = $1 AND endpoint_id = $2 AND counter_kind = 'application'`

// carryUplinkCounter moves the highest application number the endpoint's readings used under the previous rules to the
// counter of its key; an endpoint with none leaves the key's counter as it is (empty when the key was never seen).
func (r *EndpointActivationRepository) carryUplinkCounter(ctx context.Context, tx *sqlx.Tx, setup *models.EndpointSetup) error {
	var old struct {
		KeyCheck []byte `db:"key_check"`
		Counter  int64  `db:"counter"`
	}
	err := tx.GetContext(ctx, &old, sqlOldApplicationCounter, setup.TenantID, setup.EndpointID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapCopyApplicationCounter, err)
	}
	if r.naming.Fingerprint == nil {
		return storage.ErrNoKeyFingerprint
	}
	if _, err := tx.ExecContext(ctx, sqlRaiseUplinkKeyCounter, r.naming.Fingerprint(old.KeyCheck, setup.EUI.ToUint64()), old.Counter); err != nil {
		return fmt.Errorf("%s: %w", errWrapCopyApplicationCounter, err)
	}
	return nil
}

// commandsEverSent reports whether a command of the device number was handed to a base station under the present key.
func commandsEverSent(ctx context.Context, q sqlx.QueryerContext, tenantID, endpointID int64, anyCompany bool) (bool, error) {
	var sent bool
	if err := sqlx.GetContext(ctx, q, &sent, sqlCommandsEverSent, tenantID, endpointID, anyCompany); err != nil {
		return false, fmt.Errorf("%s: %w", errWrapReadSentCommands, err)
	}
	return sent, nil
}

// CommandsSentBefore reports whether a command of this company was handed to a base station under the present
// application key, which leaves the numbers it used unknown.
func (r *EndpointActivationRepository) CommandsSentBefore(ctx context.Context, tenantID, endpointID int64) (bool, error) {
	return commandsEverSent(ctx, r.db, tenantID, endpointID, false)
}

const sqlPacketNumberUnproven = `
	SELECT EXISTS (
		SELECT 1 FROM endpoints e LEFT JOIN ` + provenPacketNumber + `
		WHERE e.tenant_id = $1 AND e.id = $2 AND e.rules_status <> 'active' AND e.last_seen_at IS NOT NULL AND n.endpoint_id IS NULL)`

// PacketNumberUnproven reports whether the endpoint was heard and no signature vouches for its highest packet number.
func (r *EndpointActivationRepository) PacketNumberUnproven(ctx context.Context, tenantID, endpointID int64) (bool, error) {
	var unproven bool
	if err := r.db.GetContext(ctx, &unproven, sqlPacketNumberUnproven, tenantID, endpointID); err != nil {
		return false, fmt.Errorf("%s: %w", errWrapReadPacketNumber, err)
	}
	return unproven, nil
}

// startDownlinkCounter closes the downlink counter of a key whose commands ever left the queue, whoever queued
// them: the numbers they used are not known, so none is handed out until one is proven. Any other key starts empty.
func (r *EndpointActivationRepository) startDownlinkCounter(ctx context.Context, tx *sqlx.Tx, setup *models.EndpointSetup) error {
	sent, err := commandsEverSent(ctx, tx, setup.TenantID, setup.EndpointID, true)
	if err != nil {
		return err
	}
	if !sent {
		return nil
	}
	fingerprint, err := r.naming.followed(ctx, tx, setup)
	if err != nil {
		return err
	}
	return NewApplicationKeyCounterRepository(tx).MarkUnproven(ctx, fingerprint, models.CounterDownlink)
}

// underLock runs change with the endpoint's setup while holding its row.
func (r *EndpointActivationRepository) underLock(
	ctx context.Context, tenantID, endpointID int64, change func(tx *sqlx.Tx, setup *models.EndpointSetup) error,
) error {
	return underEndpointLock(ctx, r.db, r.endpoints.cipher, tenantID, endpointID, change)
}

// underEndpointLock runs change in one transaction with the endpoint's setup, holding its row until it commits.
func underEndpointLock(
	ctx context.Context, db *sqlx.DB, cipher keycrypto.Cipher, tenantID, endpointID int64,
	change func(tx *sqlx.Tx, setup *models.EndpointSetup) error,
) (err error) {
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapBeginTransaction, err)
	}
	defer sqlcleanup.RollbackUncommitted(tx, errWrapRollbackTransaction, &err)
	setup, err := lockEndpointSetup(ctx, tx, cipher, tenantID, endpointID)
	if err != nil {
		return err
	}
	if err = change(tx, setup); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("%s: %w", errWrapCommitTransaction, err)
	}
	return nil
}

func (r *EndpointActivationRepository) setRulesStatus(
	ctx context.Context, tx *sqlx.Tx, setup *models.EndpointSetup, status models.RulesStatus,
) error {
	if setup.RulesStatus == status {
		return nil
	}
	if _, err := tx.ExecContext(ctx, sqlSetRulesStatus, setup.TenantID, setup.EndpointID, status, r.clock.Now()); err != nil {
		return fmt.Errorf("%s: %w", errWrapSetRulesStatus, err)
	}
	return nil
}

// approvedFor reports whether the approval was given for the setup and session the endpoint has now.
func approvedFor(approval *models.ActivationApproval, setup *models.EndpointSetup) bool {
	return approval.SetupNumber == setup.SetupNumber && approval.SessionNumber == setup.SessionNumber
}

func activationApproval(ctx context.Context, q sqlx.QueryerContext, tenantID, endpointID int64) (*models.ActivationApproval, error) {
	approval := &models.ActivationApproval{}
	err := sqlx.GetContext(ctx, q, approval, sqlGetActivationApproval, tenantID, endpointID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, storage.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapGetActivationApproval, err)
	}
	return approval, nil
}

func openActivationWork(ctx context.Context, q sqlx.QueryerContext, tenantID, endpointID int64) ([]models.ActivationBlocker, error) {
	var open []models.ActivationBlocker
	for _, kind := range activationBlockers {
		var found bool
		if err := sqlx.GetContext(ctx, q, &found, kind.query, tenantID, endpointID); err != nil {
			return nil, fmt.Errorf("%s %s: %w", errWrapFindActivationBlocker, kind.blocker, err)
		}
		if found {
			open = append(open, kind.blocker)
		}
	}
	return open, nil
}
