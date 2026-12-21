package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/pkg/clock"

	"github.com/Kiloiot/kilo-service-center/KC-DB/internal/sqlcleanup"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// userColumns are the users columns read into models.User.
const userColumns = `id, external_id, external_provider_type, email, email_verified, password_hash,
			   is_admin, is_active, is_tenant_manager, is_base_station_manager,
			   is_endpoint_manager, note, first_name, last_name, company_name, created_at, updated_at`

// UserRepository implements the UserRepository interface for PostgreSQL
type UserRepository struct {
	clock clock.Clock
	db    *sqlx.DB
}

// NewUserRepository creates a new PostgreSQL User repository
func NewUserRepository(db *sqlx.DB, clk clock.Clock) *UserRepository {
	return &UserRepository{clock: clk, db: db}
}

// Create inserts a new user
func (r *UserRepository) Create(ctx context.Context, user *models.User) error {
	now := r.clock.Now().UTC()
	user.CreatedAt = now
	user.UpdatedAt = now

	query := `
		INSERT INTO users (
			id, external_id, external_provider_type, email, email_verified, password_hash,
			is_admin, is_active, is_tenant_manager, is_base_station_manager,
			is_endpoint_manager, note, first_name, last_name, company_name, created_at, updated_at
		) VALUES (
			:id, :external_id, :external_provider_type, :email, :email_verified, :password_hash,
			:is_admin, :is_active, :is_tenant_manager, :is_base_station_manager,
			:is_endpoint_manager, :note, :first_name, :last_name, :company_name, :created_at, :updated_at
		)`

	_, err := r.db.NamedExecContext(ctx, query, user)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapCreateUser, err)
	}

	return nil
}

// GetByID retrieves a user by UUID
func (r *UserRepository) GetByID(ctx context.Context, id uuid.UUID) (*models.User, error) {
	var user models.User
	query := `
		SELECT ` + userColumns + `
		FROM users
		WHERE id = $1`

	err := r.db.GetContext(ctx, &user, query, id)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf(errFmtUser, id, storage.ErrRecordNotFound)
		}
		return nil, fmt.Errorf("%s: %w", errWrapGetUser, err)
	}

	return &user, nil
}

// GetByEmail retrieves a user by email address
func (r *UserRepository) GetByEmail(ctx context.Context, email string) (*models.User, error) {
	var user models.User
	query := `
		SELECT ` + userColumns + `
		FROM users
		WHERE LOWER(TRIM(email)) = LOWER(TRIM($1))`

	err := r.db.GetContext(ctx, &user, query, email)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf(errFmtUserWithEmail, email, storage.ErrRecordNotFound)
		}
		return nil, fmt.Errorf("%s: %w", errWrapGetUserByEmail, err)
	}

	return &user, nil
}

// GetByExternalIdentity retrieves the user linked to subject at provider.
func (r *UserRepository) GetByExternalIdentity(ctx context.Context, provider, subject string) (*models.User, error) {
	var user models.User
	query := `
		SELECT ` + userColumns + `
		FROM users
		WHERE external_provider_type = $1 AND external_id = $2`

	err := r.db.GetContext(ctx, &user, query, provider, subject)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf(errFmtUserWithExternalIdentity, provider, subject, storage.ErrRecordNotFound)
		}
		return nil, fmt.Errorf("%s: %w", errWrapGetUserByExternalIdentity, err)
	}

	return &user, nil
}

// GetByUnrecordedExternalLink retrieves the user linked to subject before the
// provider of a link was recorded; the unique index allows at most one.
func (r *UserRepository) GetByUnrecordedExternalLink(ctx context.Context, subject string) (*models.User, error) {
	var user models.User
	query := `
		SELECT ` + userColumns + `
		FROM users
		WHERE external_provider_type IS NULL AND external_id = $1`

	err := r.db.GetContext(ctx, &user, query, subject)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf(errFmtUserWithUnrecordedSubject, subject, storage.ErrRecordNotFound)
		}
		return nil, fmt.Errorf("%s: %w", errWrapGetUserByUnrecordedLink, err)
	}

	return &user, nil
}

// Update writes the editable columns of user over the version it was read
// as, so it never undoes a change made since; it fails with
// storage.ErrUserChangedConcurrently when the row moved on and with
// storage.ErrRecordNotFound when it is gone. The external identity is written
// only by LinkExternalIdentity.
func (r *UserRepository) Update(ctx context.Context, user *models.User) error {
	query := `
		UPDATE users
		SET email = :email,
			email_verified = :email_verified,
			is_admin = :is_admin,
			is_active = :is_active,
			is_tenant_manager = :is_tenant_manager,
			is_base_station_manager = :is_base_station_manager,
			is_endpoint_manager = :is_endpoint_manager,
			note = :note,
			first_name = :first_name,
			last_name = :last_name,
			company_name = :company_name,
			updated_at = NOW()
		WHERE id = :id AND updated_at = :updated_at`

	result, err := r.db.NamedExecContext(ctx, query, user)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapUpdateUser, err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapGetRowsAffected, err)
	}

	if rowsAffected == 0 {
		return r.updateMiss(ctx, user.ID)
	}

	return nil
}

func (r *UserRepository) updateMiss(ctx context.Context, id uuid.UUID) error {
	var exists bool
	if err := r.db.GetContext(ctx, &exists, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1)`, id); err != nil {
		return fmt.Errorf("%s: %w", errWrapUpdateUser, err)
	}
	if !exists {
		return fmt.Errorf(errFmtUserNotFound+": %w", id, storage.ErrRecordNotFound)
	}
	return storage.ErrUserChangedConcurrently
}

// LinkExternalIdentity records the provider and subject of an active user's
// external identity, touching no other column, and revokes the user's refresh
// tokens in the same transaction. The conditions are checked on the row it
// writes, so a change since the caller read it cannot be linked over: it fails
// with storage.ErrUserInactive when the user is missing or deactivated and with
// storage.ErrExternalLinkRefused when the user is an administrator, is bound
// to another identity, or has a password on an email nobody confirmed.
func (r *UserRepository) LinkExternalIdentity(ctx context.Context, id uuid.UUID, provider, subject string) (err error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapBeginLinkExternalIdentity, err)
	}
	defer sqlcleanup.RollbackUncommitted(tx, errWrapRollbackTransaction, &err)

	result, err := tx.ExecContext(ctx, `
		UPDATE users
		SET external_provider_type = $2, external_id = $3, updated_at = NOW()
		WHERE id = $1 AND is_active AND NOT is_admin
		  AND (
		    (external_id = $3 AND external_provider_type IS NULL)
		    OR ((external_id IS NULL OR external_id = '') AND (email_verified OR password_hash IS NULL))
		  )`, id, provider, subject)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapLinkExternalIdentity, err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapGetRowsAffected, err)
	}
	if rowsAffected == 0 {
		return linkRefusal(ctx, tx, id)
	}
	if _, err = tx.ExecContext(ctx, `
		UPDATE refresh_tokens SET revoked_at = NOW()
		WHERE user_id = $1 AND revoked_at IS NULL`, id); err != nil {
		return fmt.Errorf("%s: %w", errWrapRevokeRefreshTokensForUser, err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("%s: %w", errWrapCommitLinkIdentity, err)
	}
	return nil
}

func linkRefusal(ctx context.Context, tx *sqlx.Tx, id uuid.UUID) error {
	var active bool
	err := tx.GetContext(ctx, &active, `SELECT is_active FROM users WHERE id = $1`, id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return storage.ErrUserInactive
	case err != nil:
		return fmt.Errorf("%s: %w", errWrapCheckLinkRefusal, err)
	case !active:
		return storage.ErrUserInactive
	default:
		return storage.ErrExternalLinkRefused
	}
}

// SetPasswordHash updates only the password hash field
func (r *UserRepository) SetPasswordHash(ctx context.Context, id uuid.UUID, hash string) error {
	query := `
		UPDATE users
		SET password_hash = $2, updated_at = NOW()
		WHERE id = $1`

	result, err := r.db.ExecContext(ctx, query, id, hash)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapSetPasswordHash, err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapGetRowsAffected, err)
	}

	if rowsAffected == 0 {
		return fmt.Errorf(errFmtUserNotFound, id)
	}

	return nil
}

// Delete removes a user by ID
func (r *UserRepository) Delete(ctx context.Context, id uuid.UUID) error {
	query := `DELETE FROM users WHERE id = $1`

	result, err := r.db.ExecContext(ctx, query, id)
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapDeleteUser, err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", errWrapGetRowsAffected, err)
	}

	if rowsAffected == 0 {
		return fmt.Errorf(errFmtUserNotFound, id)
	}

	return nil
}

// List returns users with pagination
func (r *UserRepository) List(ctx context.Context, limit, offset int) ([]*models.User, error) {
	var users []*models.User
	query := `
		SELECT ` + userColumns + `
		FROM users
		ORDER BY created_at DESC
		LIMIT $1 OFFSET $2`

	err := r.db.SelectContext(ctx, &users, query, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapListUsers, err)
	}

	return users, nil
}

// Count returns total user count
func (r *UserRepository) Count(ctx context.Context) (int64, error) {
	var count int64
	query := `SELECT COUNT(*) FROM users`

	err := r.db.GetContext(ctx, &count, query)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", errWrapCountUsers, err)
	}

	return count, nil
}
