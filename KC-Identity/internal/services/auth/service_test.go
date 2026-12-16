package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/config"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	svcTestSecret      = "auth-service-test-secret"
	svcTestTenantClaim = "org_id"
	svcTestEmail       = "operator@example.com"
	svcTestPassword    = "correct-horse1"
	svcTestNewPassword = "battery-staple2"
	svcTestAccessTTL   = time.Minute
	svcTestRefreshTTL  = time.Hour
	svcTestLocalLogin  = true
	svcTestRefresh     = true
)

var (
	errSvcTestStoreDown   = errors.New("refresh token store unavailable")
	errSvcTestSigningDown = errors.New("signing key unavailable")
)

// userMemory is a user store whose lookups miss with a wrapped
// storage.ErrRecordNotFound, like the real one.
type userMemory struct {
	mu    sync.Mutex
	users map[uuid.UUID]*models.User
}

func (m *userMemory) GetByID(_ context.Context, id uuid.UUID) (*models.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	user, ok := m.users[id]
	if !ok {
		return nil, fmt.Errorf("user %s: %w", id, storage.ErrRecordNotFound)
	}
	copied := *user
	return &copied, nil
}

func (m *userMemory) GetByEmail(_ context.Context, email string) (*models.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, user := range m.users {
		if user.Email == email {
			copied := *user
			return &copied, nil
		}
	}
	return nil, fmt.Errorf("user %s: %w", email, storage.ErrRecordNotFound)
}

func (m *userMemory) SetPasswordHash(_ context.Context, id uuid.UUID, hash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.users[id].PasswordHash = &hash
	return nil
}

// tokenMemory honours the refresh token store contract: an unknown hash is
// (nil, nil), a session opens only for an active owner who still has the
// verified password, and Rotate claims only a usable token of an active
// owner. createErr and rotateErr, when set, replace those outcomes.
type tokenMemory struct {
	mu        sync.Mutex
	byHash    map[string]*models.RefreshToken
	owners    UserStore
	createErr error
	rotateErr error
	revokeErr error
	revokes   int
}

func (m *tokenMemory) CreateForPassword(ctx context.Context, token *models.RefreshToken, passwordHash string) error {
	if m.createErr != nil {
		return m.createErr
	}
	owner, err := m.owners.GetByID(ctx, token.UserID)
	if err != nil || !owner.IsActive {
		return storage.ErrUserInactive
	}
	if owner.PasswordHash == nil || *owner.PasswordHash != passwordHash {
		return storage.ErrUserCredentialsChanged
	}
	m.seed(token)
	return nil
}

func (m *tokenMemory) seed(token *models.RefreshToken) {
	m.mu.Lock()
	defer m.mu.Unlock()
	stored := *token
	m.byHash[token.TokenHash] = &stored
}

func (m *tokenMemory) GetByHash(_ context.Context, tokenHash string) (*models.RefreshToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	token, ok := m.byHash[tokenHash]
	if !ok {
		return nil, nil
	}
	copied := *token
	return &copied, nil
}

func (m *tokenMemory) Rotate(ctx context.Context, oldTokenID uuid.UUID, newToken *models.RefreshToken) error {
	if m.rotateErr != nil {
		return m.rotateErr
	}
	owner, err := m.owners.GetByID(ctx, newToken.UserID)
	if err != nil || !owner.IsActive {
		return storage.ErrUserInactive
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, token := range m.byHash {
		if token.ID == oldTokenID && token.UserID == newToken.UserID && token.IsValid() {
			token.ReplacedBy = &newToken.ID
			stored := *newToken
			m.byHash[newToken.TokenHash] = &stored
			return nil
		}
	}
	return storage.ErrRefreshTokenNotClaimable
}

func (m *tokenMemory) RevokeByUserID(_ context.Context, userID uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revokes++
	if m.revokeErr != nil {
		return m.revokeErr
	}
	now := time.Now().UTC()
	for _, token := range m.byHash {
		if token.UserID == userID && token.RevokedAt == nil {
			token.RevokedAt = &now
		}
	}
	return nil
}

func (m *tokenMemory) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.byHash)
}

// allowAllAttempts admits every sign-in attempt, so these tests exercise the
// session rules without the sign-in limits.
type allowAllAttempts struct{}

func (allowAllAttempts) ReserveAttempt(context.Context, string, string, LoginLimits) (bool, error) {
	return true, nil
}
func (allowAllAttempts) ReleaseAttempt(context.Context, string, string) error { return nil }
func (allowAllAttempts) RecordSuccess(context.Context, string, string) error  { return nil }
func (allowAllAttempts) ResetAccount(context.Context, string) error           { return nil }

var unlimitedLogins = LoginLockout{Attempts: allowAllAttempts{}}

// authFixture wires a real token issuer to in-memory stores holding one user.
type authFixture struct {
	svc    *Service
	issuer *JWTTokenIssuer
	users  *userMemory
	tokens *tokenMemory
	user   *models.User
}

func newAuthFixture(t *testing.T, active bool) authFixture {
	t.Helper()
	salt := make([]byte, config.AuthPBKDF2SaltLength)
	_, err := rand.Read(salt)
	require.NoError(t, err)
	hash := HashPassword(svcTestPassword, salt, config.AuthPBKDF2Iterations)
	user := &models.User{ID: uuid.New(), Email: svcTestEmail, IsActive: active, PasswordHash: &hash}
	users := &userMemory{users: map[uuid.UUID]*models.User{user.ID: user}}
	tokens := &tokenMemory{byHash: map[string]*models.RefreshToken{}, owners: users}
	issuer := NewJWTTokenIssuer([]byte(svcTestSecret), svcTestTenantClaim, "", "", svcTestAccessTTL, svcTestRefreshTTL)
	svc := NewService(users, oneMembership{}, tokens, issuer, svcTestLocalLogin, svcTestRefresh, unlimitedLogins, logger.NewNop())
	return authFixture{svc: svc, issuer: issuer, users: users, tokens: tokens, user: user}
}

// seedRefreshToken stores a refresh token of the fixture user shaped by edit
// and returns the raw token a client would present.
func (f authFixture) seedRefreshToken(t *testing.T, edit func(*models.RefreshToken)) string {
	t.Helper()
	raw, err := f.issuer.IssueRefreshToken(f.user.ID)
	require.NoError(t, err)
	token := &models.RefreshToken{
		ID:        uuid.New(),
		UserID:    f.user.ID,
		TokenHash: HashRefreshToken(raw),
		IssuedAt:  time.Now().UTC(),
		ExpiresAt: time.Now().UTC().Add(svcTestRefreshTTL),
	}
	edit(token)
	f.tokens.seed(token)
	return raw
}

func (f authFixture) stored(t *testing.T, raw string) *models.RefreshToken {
	t.Helper()
	token, err := f.tokens.GetByHash(testutil.TestContext(), HashRefreshToken(raw))
	require.NoError(t, err)
	require.NotNil(t, token)
	return token
}

func keepToken(*models.RefreshToken) {}

func TestLogin_IssuesTokensOnlyToActiveUsers(t *testing.T) {
	tests := []struct {
		name       string
		active     bool
		wantErr    error
		wantTokens int
	}{
		{name: "active user", active: true, wantTokens: 1},
		{name: "deactivated user", active: false, wantErr: ErrUserNotActive},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAuthFixture(t, tt.active)

			result, err := f.svc.Login(testutil.TestContext(), svcTestEmail, svcTestPassword)

			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.wantTokens, f.tokens.count())
			if tt.wantErr != nil {
				assert.Nil(t, result)
				return
			}
			assert.NotEmpty(t, result.Tokens.AccessToken)
			assert.NotEmpty(t, result.Tokens.RefreshToken)
		})
	}
}

// staleByEmail answers sign-in lookups with the account as it was before a
// concurrent change, while every other read sees the change.
type staleByEmail struct {
	*userMemory
	snapshot models.User
}

func (s staleByEmail) GetByEmail(context.Context, string) (*models.User, error) {
	copied := s.snapshot
	return &copied, nil
}

func TestLogin_RefusesWhenTheAccountChangesBeforeTheSessionOpens(t *testing.T) {
	tests := []struct {
		name      string
		change    func(*models.User)
		createErr error
		wantErr   error
	}{
		{name: "deactivated after the password check", change: func(u *models.User) { u.IsActive = false }, wantErr: ErrUserNotActive},
		{name: "password changed after the password check", change: func(u *models.User) { u.PasswordHash = ptrTo("pbkdf2-newer") }, wantErr: ErrInvalidCredentials},
		{name: "session store failure", change: func(*models.User) {}, createErr: errSvcTestStoreDown, wantErr: errSvcTestStoreDown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAuthFixture(t, true)
			stale := staleByEmail{userMemory: f.users, snapshot: *f.user}
			tt.change(f.user)
			f.tokens.createErr = tt.createErr
			svc := NewService(stale, oneMembership{}, f.tokens, f.issuer, svcTestLocalLogin, svcTestRefresh, unlimitedLogins, logger.NewNop())

			result, err := svc.Login(testutil.TestContext(), svcTestEmail, svcTestPassword)

			require.ErrorIs(t, err, tt.wantErr)
			assert.Nil(t, result, "a refused session must return no token at all")
			assert.Zero(t, f.tokens.count())
		})
	}
}

func ptrTo(s string) *string { return &s }

// failingAccessIssuer signs refresh tokens but cannot sign access tokens.
type failingAccessIssuer struct{ *JWTTokenIssuer }

func (failingAccessIssuer) IssueAccessToken(uuid.UUID, *uuid.UUID) (string, error) {
	return "", errSvcTestSigningDown
}

func TestLogin_OpensNoSessionWhenTheAccessTokenCannotBeSigned(t *testing.T) {
	f := newAuthFixture(t, true)
	svc := NewService(f.users, oneMembership{}, f.tokens, failingAccessIssuer{f.issuer}, svcTestLocalLogin, svcTestRefresh, unlimitedLogins, logger.NewNop())

	result, err := svc.Login(testutil.TestContext(), svcTestEmail, svcTestPassword)

	require.ErrorIs(t, err, errSvcTestSigningDown)
	assert.Nil(t, result)
	assert.Zero(t, f.tokens.count(), "no session may be stored without a token to return")
}

func TestRefreshTokens_RotatesAUsableToken(t *testing.T) {
	f := newAuthFixture(t, true)
	raw := f.seedRefreshToken(t, keepToken)

	tokens, err := f.svc.RefreshTokens(testutil.TestContext(), raw)

	require.NoError(t, err)
	require.NotNil(t, tokens)
	assert.NotEmpty(t, tokens.AccessToken)
	require.NotEqual(t, raw, tokens.RefreshToken)
	successor := f.stored(t, tokens.RefreshToken)
	assert.True(t, successor.IsValid())
	old := f.stored(t, raw)
	require.NotNil(t, old.ReplacedBy)
	assert.Equal(t, successor.ID, *old.ReplacedBy)
	assert.Zero(t, f.tokens.revokes)
}

func TestRefreshTokens_RefusesUnusableTokens(t *testing.T) {
	past := time.Now().UTC().Add(-time.Minute)
	successor := uuid.New()
	tests := []struct {
		name        string
		edit        func(*models.RefreshToken)
		unknown     bool
		wantErr     error
		wantRevokes int
	}{
		{name: "revoked", edit: func(tok *models.RefreshToken) { tok.RevokedAt = &past }, wantErr: ErrRefreshTokenRevoked},
		{name: "replaced is reuse and ends every session", edit: func(tok *models.RefreshToken) { tok.ReplacedBy = &successor }, wantErr: ErrRefreshTokenReused, wantRevokes: 1},
		{name: "expired", edit: func(tok *models.RefreshToken) { tok.ExpiresAt = past }, wantErr: ErrInvalidRefreshToken},
		{name: "unknown to the store", edit: keepToken, unknown: true, wantErr: ErrInvalidRefreshToken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAuthFixture(t, true)
			raw := f.seedRefreshToken(t, tt.edit)
			if tt.unknown {
				raw = f.seedRefreshToken(t, func(tok *models.RefreshToken) { tok.TokenHash = "other" })
			}
			before := f.tokens.count()

			tokens, err := f.svc.RefreshTokens(testutil.TestContext(), raw)

			require.ErrorIs(t, err, tt.wantErr)
			assert.Nil(t, tokens)
			assert.Equal(t, before, f.tokens.count(), "a refused refresh must not store a token")
			assert.Equal(t, tt.wantRevokes, f.tokens.revokes)
		})
	}
}

func TestRefreshTokens_RefusesADeactivatedUserAndEndsTheirSessions(t *testing.T) {
	f := newAuthFixture(t, false)
	raw := f.seedRefreshToken(t, keepToken)

	tokens, err := f.svc.RefreshTokens(testutil.TestContext(), raw)

	require.ErrorIs(t, err, ErrUserNotActive)
	assert.Nil(t, tokens)
	assert.Equal(t, 1, f.tokens.count(), "no successor may be stored")
	assert.Equal(t, 1, f.tokens.revokes)
	assert.True(t, f.stored(t, raw).IsRevoked())
}

func TestRefreshTokens_MapsARefusedRotation(t *testing.T) {
	tests := []struct {
		name        string
		rotateErr   error
		wantErr     error
		wantRevokes int
	}{
		{name: "another request claimed the token first is not reuse", rotateErr: storage.ErrRefreshTokenNotClaimable, wantErr: ErrInvalidRefreshToken},
		{name: "user deactivated during the rotation loses every session", rotateErr: storage.ErrUserInactive, wantErr: ErrUserNotActive, wantRevokes: 1},
		{name: "store failure", rotateErr: errSvcTestStoreDown, wantErr: errSvcTestStoreDown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAuthFixture(t, true)
			raw := f.seedRefreshToken(t, keepToken)
			f.tokens.rotateErr = tt.rotateErr

			tokens, err := f.svc.RefreshTokens(testutil.TestContext(), raw)

			require.ErrorIs(t, err, tt.wantErr)
			assert.Nil(t, tokens)
			assert.Equal(t, tt.wantRevokes, f.tokens.revokes)
		})
	}
}

func TestRefreshTokens_PresentingARotatedTokenAgainIsReuse(t *testing.T) {
	f := newAuthFixture(t, true)
	raw := f.seedRefreshToken(t, keepToken)
	first, err := f.svc.RefreshTokens(testutil.TestContext(), raw)
	require.NoError(t, err)

	_, err = f.svc.RefreshTokens(testutil.TestContext(), raw)

	require.ErrorIs(t, err, ErrRefreshTokenReused)
	assert.True(t, f.stored(t, first.RefreshToken).IsRevoked(), "reuse must revoke the successor too")
}

func TestChangePassword_EndsOldSessionsOrReportsWhyNot(t *testing.T) {
	tests := []struct {
		name      string
		revokeErr error
		wantErr   error
	}{
		{name: "old sessions are revoked"},
		{name: "a failed revocation is reported", revokeErr: errSvcTestStoreDown, wantErr: errSvcTestStoreDown},
		{name: "a failed revocation says the password was stored", revokeErr: errSvcTestStoreDown, wantErr: ErrPasswordChangedSessionsKept},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newAuthFixture(t, true)
			raw := f.seedRefreshToken(t, keepToken)
			f.tokens.revokeErr = tt.revokeErr

			err := f.svc.ChangePassword(testutil.TestContext(), f.user.ID, svcTestPassword, svcTestNewPassword)

			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, 1, f.tokens.revokes)
			assert.Equal(t, tt.revokeErr == nil, f.stored(t, raw).IsRevoked())
		})
	}
}
