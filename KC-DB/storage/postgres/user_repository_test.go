package postgres

import (
	"testing"
	"time"

	"github.com/Kiloiot/kilo-service-center/pkg/clock"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUserRepository_Create_Success tests successful user creation
func TestUserRepository_Create_Success(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := SetupTestDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("failed to close db: %v", err)
		}
	}()

	repo := NewUserRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	userID := uuid.New()
	user := &models.User{
		ID:            userID,
		Email:         "test-create@example.com",
		EmailVerified: true,
		IsAdmin:       false,
		IsActive:      true,
	}

	// Cleanup after test
	defer func() {
		_, _ = db.Exec("DELETE FROM users WHERE id = $1", userID)
	}()

	// Test: Create user
	err := repo.Create(ctx, user)
	require.NoError(t, err)
	assert.False(t, user.CreatedAt.IsZero())
	assert.False(t, user.UpdatedAt.IsZero())
}

// TestUserRepository_GetByID_Success tests successful user retrieval by ID
func TestUserRepository_GetByID_Success(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := SetupTestDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("failed to close db: %v", err)
		}
	}()

	repo := NewUserRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	userID := uuid.New()
	user := &models.User{
		ID:            userID,
		Email:         "test-getbyid@example.com",
		EmailVerified: true,
		IsAdmin:       true,
		IsActive:      true,
	}

	// Cleanup after test
	defer func() {
		_, _ = db.Exec("DELETE FROM users WHERE id = $1", userID)
	}()

	// Create user first
	err := repo.Create(ctx, user)
	require.NoError(t, err)

	// Test: Get user by ID
	retrieved, err := repo.GetByID(ctx, userID)
	require.NoError(t, err)
	assert.Equal(t, userID, retrieved.ID)
	assert.Equal(t, "test-getbyid@example.com", retrieved.Email)
	assert.True(t, retrieved.IsAdmin)
}

// TestUserRepository_GetByID_NotFound tests user not found scenario
func TestUserRepository_GetByID_NotFound(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := SetupTestDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("failed to close db: %v", err)
		}
	}()

	repo := NewUserRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	// Test: Get non-existent user
	nonExistentID := uuid.New()
	_, err := repo.GetByID(ctx, nonExistentID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}

// TestUserRepository_GetByEmail_Success tests successful user retrieval by email
func TestUserRepository_GetByEmail_Success(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := SetupTestDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("failed to close db: %v", err)
		}
	}()

	repo := NewUserRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	userID := uuid.New()
	email := "test-getbyemail@example.com"
	user := &models.User{
		ID:            userID,
		Email:         email,
		EmailVerified: false,
		IsAdmin:       false,
		IsActive:      true,
	}

	// Cleanup after test
	defer func() {
		_, _ = db.Exec("DELETE FROM users WHERE id = $1", userID)
	}()

	// Create user first
	err := repo.Create(ctx, user)
	require.NoError(t, err)

	// Test: Get user by email
	retrieved, err := repo.GetByEmail(ctx, email)
	require.NoError(t, err)
	assert.Equal(t, userID, retrieved.ID)
	assert.Equal(t, email, retrieved.Email)
}

// TestUserRepository_Update_Success tests successful user update
func TestUserRepository_Update_Success(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := SetupTestDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("failed to close db: %v", err)
		}
	}()

	repo := NewUserRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	userID := uuid.New()
	user := &models.User{
		ID:            userID,
		Email:         "test-update@example.com",
		EmailVerified: false,
		IsAdmin:       false,
		IsActive:      true,
	}

	// Cleanup after test
	defer func() {
		_, _ = db.Exec("DELETE FROM users WHERE id = $1", userID)
	}()

	// Create user first
	err := repo.Create(ctx, user)
	require.NoError(t, err)

	// Update user
	user.EmailVerified = true
	user.IsAdmin = true
	user.Email = "test-update-new@example.com"

	err = repo.Update(ctx, user)
	require.NoError(t, err)

	// Verify update
	retrieved, err := repo.GetByID(ctx, userID)
	require.NoError(t, err)
	assert.True(t, retrieved.EmailVerified)
	assert.True(t, retrieved.IsAdmin)
	assert.Equal(t, "test-update-new@example.com", retrieved.Email)
}

func TestUserRepository_LinkExternalIdentity_WritesOnlyTheIdentityOfAnActiveUser(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	const subject = "idp-subject-link"
	tests := []struct {
		name    string
		active  bool
		missing bool
		wantErr error
	}{
		{name: "active user is linked", active: true},
		{name: "deactivated user is refused and stays deactivated", active: false, wantErr: storage.ErrUserInactive},
		{name: "missing user is refused", missing: true, wantErr: storage.ErrUserInactive},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := SetupTestDB(t)
			repo := NewUserRepository(db, clock.SystemClock{})
			ctx := testutil.TestContext()
			userID := uuid.New()
			note := "kept as is"
			t.Cleanup(func() {
				if _, err := db.Exec("DELETE FROM users WHERE id = $1", userID); err != nil {
					t.Logf("cleanup user: %v", err)
				}
				if err := db.Close(); err != nil {
					t.Logf("failed to close db: %v", err)
				}
			})
			if !tt.missing {
				require.NoError(t, repo.Create(ctx, &models.User{ID: userID, Email: "link-" + userID.String() + "@example.com", IsActive: tt.active, Note: &note}))
			}

			err := repo.LinkExternalIdentity(ctx, userID, models.ExternalProviderOIDC, subject)

			require.ErrorIs(t, err, tt.wantErr)
			if tt.missing {
				return
			}
			got, err := repo.GetByID(ctx, userID)
			require.NoError(t, err)
			assert.Equal(t, tt.active, got.IsActive)
			require.NotNil(t, got.Note)
			assert.Equal(t, note, *got.Note)
			if tt.wantErr != nil {
				assert.Nil(t, got.ExternalID)
				assert.Nil(t, got.ExternalProviderType)
				return
			}
			require.NotNil(t, got.ExternalID)
			assert.Equal(t, subject, *got.ExternalID)
			require.NotNil(t, got.ExternalProviderType)
			assert.Equal(t, models.ExternalProviderOIDC, *got.ExternalProviderType)
		})
	}
}

// TestUserRepository_SetPasswordHash_Success tests password hash update
func TestUserRepository_SetPasswordHash_Success(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := SetupTestDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("failed to close db: %v", err)
		}
	}()

	repo := NewUserRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	userID := uuid.New()
	user := &models.User{
		ID:            userID,
		Email:         "test-setpassword@example.com",
		EmailVerified: true,
		IsAdmin:       false,
		IsActive:      true,
	}

	// Cleanup after test
	defer func() {
		_, _ = db.Exec("DELETE FROM users WHERE id = $1", userID)
	}()

	// Create user first
	err := repo.Create(ctx, user)
	require.NoError(t, err)

	// Set password hash (PHC format example)
	passwordHash := "$pbkdf2-sha512$i=100000$somesaltvalue$somehashvalue"
	err = repo.SetPasswordHash(ctx, userID, passwordHash)
	require.NoError(t, err)

	// Verify password was set
	retrieved, err := repo.GetByID(ctx, userID)
	require.NoError(t, err)
	require.NotNil(t, retrieved.PasswordHash)
	assert.Equal(t, passwordHash, *retrieved.PasswordHash)
}

// TestUserRepository_Delete_Success tests successful user deletion
func TestUserRepository_Delete_Success(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := SetupTestDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("failed to close db: %v", err)
		}
	}()

	repo := NewUserRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	userID := uuid.New()
	user := &models.User{
		ID:            userID,
		Email:         "test-delete@example.com",
		EmailVerified: true,
		IsAdmin:       false,
		IsActive:      true,
	}

	// Create user first
	err := repo.Create(ctx, user)
	require.NoError(t, err)

	// Test: Delete user
	err = repo.Delete(ctx, userID)
	require.NoError(t, err)

	// Verify deletion
	_, err = repo.GetByID(ctx, userID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}

// TestUserRepository_List_Success tests user listing with pagination
func TestUserRepository_List_Success(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := SetupTestDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("failed to close db: %v", err)
		}
	}()

	repo := NewUserRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	// Create multiple test users
	userIDs := make([]uuid.UUID, 3)
	for i := 0; i < 3; i++ {
		userIDs[i] = uuid.New()
		user := &models.User{
			ID:            userIDs[i],
			Email:         "test-list-" + userIDs[i].String()[:8] + "@example.com",
			EmailVerified: true,
			IsAdmin:       false,
			IsActive:      true,
		}
		err := repo.Create(ctx, user)
		require.NoError(t, err)
	}

	// Cleanup after test
	defer func() {
		for _, id := range userIDs {
			_, _ = db.Exec("DELETE FROM users WHERE id = $1", id)
		}
	}()

	// Test: List users with pagination
	users, err := repo.List(ctx, 10, 0)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(users), 3)
}

// TestUserRepository_Count_Success tests user count
func TestUserRepository_Count_Success(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}

	db := SetupTestDB(t)
	defer func() {
		if err := db.Close(); err != nil {
			t.Logf("failed to close db: %v", err)
		}
	}()

	repo := NewUserRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()

	// Get initial count
	initialCount, err := repo.Count(ctx)
	require.NoError(t, err)

	// Create a test user
	userID := uuid.New()
	user := &models.User{
		ID:            userID,
		Email:         "test-count@example.com",
		EmailVerified: true,
		IsAdmin:       false,
		IsActive:      true,
	}

	// Cleanup after test
	defer func() {
		_, _ = db.Exec("DELETE FROM users WHERE id = $1", userID)
	}()

	err = repo.Create(ctx, user)
	require.NoError(t, err)

	// Test: Count should increase by 1
	newCount, err := repo.Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, initialCount+1, newCount)
}

// The link conditions hold on the row the link writes, and the account's
// sessions end with the link, so a session opened before it does not outlive it.
func TestUserRepository_LinkExternalIdentity_RefusesWhatItMayNotLinkAndEndsSessions(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	other := "another-subject"
	hash := "local-password-hash"
	tests := []struct {
		name    string
		user    models.User
		wantErr error
	}{
		{name: "administrator", user: models.User{IsActive: true, IsAdmin: true, EmailVerified: true}, wantErr: storage.ErrExternalLinkRefused},
		{name: "bound to another identity", user: models.User{IsActive: true, EmailVerified: true, ExternalID: &other}, wantErr: storage.ErrExternalLinkRefused},
		{name: "password on an unconfirmed email", user: models.User{IsActive: true, PasswordHash: &hash}, wantErr: storage.ErrExternalLinkRefused},
		{name: "password on a confirmed email", user: models.User{IsActive: true, EmailVerified: true, PasswordHash: &hash}},
		{name: "no password", user: models.User{IsActive: true}},
	}
	db := SetupTestDB(t)
	repo := NewUserRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user := tt.user
			user.ID = uuid.New()
			subject := "idp-subject-" + user.ID.String()
			user.Email = "guard-" + user.ID.String() + "@example.com"
			require.NoError(t, repo.Create(ctx, &user))
			tokenID := uuid.New()
			_, err := db.NamedExec(insertRefreshTokenQuery, &models.RefreshToken{
				ID: tokenID, UserID: user.ID, TokenHash: "guard" + tokenID.String()[:8],
				IssuedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Hour),
			})
			require.NoError(t, err)

			err = repo.LinkExternalIdentity(ctx, user.ID, models.ExternalProviderOIDC, subject)

			require.ErrorIs(t, err, tt.wantErr)
			got, err := repo.GetByID(ctx, user.ID)
			require.NoError(t, err)
			var revoked bool
			require.NoError(t, db.Get(&revoked, `SELECT revoked_at IS NOT NULL FROM refresh_tokens WHERE id = $1`, tokenID))
			if tt.wantErr != nil {
				assert.Equal(t, user.ExternalID, got.ExternalID, "a refused link writes nothing")
				assert.False(t, revoked, "a refused link keeps the sessions")
				return
			}
			require.NotNil(t, got.ExternalID)
			assert.Equal(t, subject, *got.ExternalID)
			assert.True(t, revoked, "the link ends the sessions opened before it")
		})
	}
}

func TestUserRepository_Update_RefusesAStaleVersionAndKeepsTheIdentity(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test")
	}
	db := SetupTestDB(t)
	repo := NewUserRepository(db, clock.SystemClock{})
	ctx := testutil.TestContext()
	id := uuid.New()
	require.NoError(t, repo.Create(ctx, &models.User{ID: id, Email: "stale-" + id.String() + "@example.com", IsActive: true, EmailVerified: true}))
	read, err := repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.NoError(t, repo.LinkExternalIdentity(ctx, id, models.ExternalProviderOIDC, "subject-"+id.String()))

	note := "edited from a stale read"
	read.Note = &note
	require.ErrorIs(t, repo.Update(ctx, read), storage.ErrUserChangedConcurrently)

	fresh, err := repo.GetByID(ctx, id)
	require.NoError(t, err)
	fresh.Note = &note
	fresh.ExternalID = nil
	require.NoError(t, repo.Update(ctx, fresh))
	got, err := repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, got.ExternalID, "an edit never writes the external identity")
	assert.Equal(t, note, *got.Note)

	gone := *got
	gone.ID = uuid.New()
	require.ErrorIs(t, repo.Update(ctx, &gone), storage.ErrRecordNotFound)
}
