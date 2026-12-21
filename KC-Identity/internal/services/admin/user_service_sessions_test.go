package admin

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/config"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	authadapters "github.com/Kiloiot/kilo-service-center/KC-Identity/internal/adapters/auth"
	"github.com/Kiloiot/kilo-service-center/KC-Identity/internal/services/auth"
	"github.com/Kiloiot/kilo-service-center/KC-Identity/internal/services/grpcservices"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

const (
	sessionTestSecret        = "admin-reset-session-test-secret"
	sessionTestTenantClaim   = "org_id"
	sessionTestEmail         = "operator@example.com"
	sessionTestOldPassword   = "compromised1"
	sessionTestNewPassword   = "replacement2"
	sessionTestLocalLogin    = true
	sessionTestUserActive    = true
	sessionTestRefresh       = true
	sessionTestAccessTTL     = time.Minute
	sessionTestRefreshTTL    = time.Hour
	sessionTestLockoutWindow = 15 * time.Minute
	sessionTestKnownFor      = 24 * time.Hour
	sessionTestWrongPassword = "not-the-password"
	sessionTestAttacker      = "203.0.113.66"
	sessionTestOwner         = "198.51.100.10"
	sessionTestParallelLogin = 50
)

var (
	errSessionRevokeUnavailable = errors.New("refresh token store unavailable")
	errAttemptStoreUnavailable  = errors.New("attempt store unavailable")
)

// refreshTokenMemory honours the refresh token store contract: an unknown
// hash is (nil, nil), a session opens only for an active owner who still has
// the verified password, and Rotate claims only a usable token of an active
// owner.
type refreshTokenMemory struct {
	mu        sync.Mutex
	byHash    map[string]*models.RefreshToken
	owners    UserAdminStore
	revokeErr error
}

func newRefreshTokenMemory(owners UserAdminStore) *refreshTokenMemory {
	return &refreshTokenMemory{byHash: map[string]*models.RefreshToken{}, owners: owners}
}

func (m *refreshTokenMemory) CreateForPassword(ctx context.Context, token *models.RefreshToken, passwordHash string) error {
	owner, err := m.owners.GetByID(ctx, token.UserID)
	if err != nil || !owner.IsActive {
		return storage.ErrUserInactive
	}
	if owner.PasswordHash == nil || *owner.PasswordHash != passwordHash {
		return storage.ErrUserCredentialsChanged
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	stored := *token
	m.byHash[token.TokenHash] = &stored
	return nil
}

func (m *refreshTokenMemory) GetByHash(_ context.Context, tokenHash string) (*models.RefreshToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	token, ok := m.byHash[tokenHash]
	if !ok {
		return nil, nil
	}
	copied := *token
	return &copied, nil
}

func (m *refreshTokenMemory) Rotate(ctx context.Context, oldTokenID uuid.UUID, newToken *models.RefreshToken) error {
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

func (m *refreshTokenMemory) RevokeByUserID(_ context.Context, userID uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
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

type singleMembership struct{}

func (singleMembership) ListUserMemberships(context.Context, uuid.UUID) ([]*models.OrganizationMembershipWithOrg, error) {
	return []*models.OrganizationMembershipWithOrg{{OrgID: uuid.New(), Role: models.OrganizationRoleMember}}, nil
}

// oneUserStore holds a single account that follows SetPasswordHash and Update.
func oneUserStore(t *testing.T) (*mockUserStore, uuid.UUID) {
	t.Helper()
	salt := make([]byte, config.AuthPBKDF2SaltLength)
	hash := auth.HashPassword(sessionTestOldPassword, salt, config.AuthPBKDF2Iterations)
	user := &models.User{ID: uuid.New(), Email: sessionTestEmail, IsActive: sessionTestUserActive, PasswordHash: &hash}
	var mu sync.Mutex
	current := func() (*models.User, error) {
		mu.Lock()
		defer mu.Unlock()
		copied := *user
		return &copied, nil
	}
	return &mockUserStore{
		getByIDFn:    func(context.Context, uuid.UUID) (*models.User, error) { return current() },
		getByEmailFn: func(context.Context, string) (*models.User, error) { return current() },
		setPasswordFn: func(_ context.Context, _ uuid.UUID, newHash string) error {
			mu.Lock()
			defer mu.Unlock()
			user.PasswordHash = &newHash
			return nil
		},
		updateFn: func(_ context.Context, updated *models.User) error {
			mu.Lock()
			defer mu.Unlock()
			applyStoredUpdate(user, updated)
			return nil
		},
		deleteFn: func(context.Context, uuid.UUID) error { return nil },
	}, user.ID
}

// applyStoredUpdate copies the columns UserRepository.Update writes; the
// password hash and the external identity are never among them.
func applyStoredUpdate(stored, updated *models.User) {
	stored.Email = updated.Email
	stored.EmailVerified = updated.EmailVerified
	stored.IsAdmin = updated.IsAdmin
	stored.IsActive = updated.IsActive
	stored.IsTenantManager = updated.IsTenantManager
	stored.IsBaseStationManager = updated.IsBaseStationManager
	stored.IsEndpointManager = updated.IsEndpointManager
	stored.Note = updated.Note
	stored.FirstName = updated.FirstName
	stored.LastName = updated.LastName
	stored.CompanyName = updated.CompanyName
}

func sessionAuthService(users auth.UserStore, tokens auth.RefreshTokenStore) *auth.Service {
	return sessionAuthServiceWith(users, tokens, newLoginFailures())
}

func newLoginFailures() *authadapters.MemoryLoginFailureStore {
	return authadapters.NewMemoryLoginFailureStore(sessionTestLockoutWindow, sessionTestKnownFor, config.AuthLoginAttemptMemoryMaxAccounts)
}

func sessionAuthServiceWith(users auth.UserStore, tokens auth.RefreshTokenStore, failures auth.LoginAttemptStore) *auth.Service {
	issuer := auth.NewJWTTokenIssuer([]byte(sessionTestSecret), sessionTestTenantClaim, "", "", sessionTestAccessTTL, sessionTestRefreshTTL)
	lockout := auth.LoginLockout{Attempts: failures, Limits: auth.LoginLimits{
		PerClient:  config.DefaultAuthLoginLockoutMaxFailures,
		PerAccount: config.DefaultAuthLoginLockoutAccountMaxFailures,
	}}
	return auth.NewService(users, singleMembership{}, tokens, issuer, sessionTestLocalLogin, sessionTestRefresh, lockout, newTestLogger())
}

func fromClient(address string) context.Context {
	return pkgcontext.WithClientAddress(testutil.TestContext(), address)
}

func TestUpdatePassword_RefusesRefreshTokensIssuedBeforeTheReset(t *testing.T) {
	ctx := testutil.TestContext()
	users, userID := oneUserStore(t)
	tokens := newRefreshTokenMemory(users)
	login := sessionAuthService(users, tokens)
	admin := NewUserAdminService(users, tokens, newLoginFailures(), newTestLogger())

	session, err := login.Login(ctx, sessionTestEmail, sessionTestOldPassword)
	require.NoError(t, err)
	require.NotEmpty(t, session.Tokens.RefreshToken)

	require.NoError(t, admin.UpdatePassword(ctx, userID, sessionTestNewPassword))

	_, err = login.RefreshTokens(ctx, session.Tokens.RefreshToken)
	require.ErrorIs(t, err, auth.ErrRefreshTokenRevoked)
}

func TestUpdatePassword_ReportsASessionRevocationFailure(t *testing.T) {
	ctx := testutil.TestContext()
	users, userID := oneUserStore(t)
	tokens := newRefreshTokenMemory(users)
	tokens.revokeErr = errSessionRevokeUnavailable
	admin := NewUserAdminService(users, tokens, newLoginFailures(), newTestLogger())

	err := admin.UpdatePassword(ctx, userID, sessionTestNewPassword)
	require.ErrorIs(t, err, errSessionRevokeUnavailable)
	require.ErrorIs(t, err, auth.ErrPasswordChangedSessionsKept, "the caller must learn that the new password was stored")
}

func TestUpdate_DeactivationEndsSessionsAndRefusesRefresh(t *testing.T) {
	ctx := testutil.TestContext()
	users, userID := oneUserStore(t)
	tokens := newRefreshTokenMemory(users)
	login := sessionAuthService(users, tokens)
	admin := NewUserAdminService(users, tokens, newLoginFailures(), newTestLogger())

	session, err := login.Login(ctx, sessionTestEmail, sessionTestOldPassword)
	require.NoError(t, err)
	inactive := !sessionTestUserActive

	_, err = admin.Update(ctx, userID, &grpcservices.UserUpdateRequest{IsActive: &inactive})
	require.NoError(t, err)

	stored, err := tokens.GetByHash(ctx, auth.HashRefreshToken(session.Tokens.RefreshToken))
	require.NoError(t, err)
	require.NotNil(t, stored)
	require.True(t, stored.IsRevoked(), "deactivation must revoke the refresh token")
	tokensAfter, err := login.RefreshTokens(ctx, session.Tokens.RefreshToken)
	require.ErrorIs(t, err, auth.ErrRefreshTokenRevoked)
	require.Nil(t, tokensAfter)
}

// countingRevoker records every session revocation.
type countingRevoker struct{ calls int }

func (c *countingRevoker) RevokeByUserID(context.Context, uuid.UUID) error {
	c.calls++
	return nil
}

func TestUpdate_RevokesSessionsOnEveryDeactivatingRequest(t *testing.T) {
	active, inactive := true, false
	note := "rotated on-call duty"
	tests := []struct {
		name        string
		startActive bool
		req         grpcservices.UserUpdateRequest
		wantRevokes int
	}{
		{name: "active user deactivated", startActive: true, req: grpcservices.UserUpdateRequest{IsActive: &inactive}, wantRevokes: 1},
		{name: "inactive user deactivated again", startActive: false, req: grpcservices.UserUpdateRequest{IsActive: &inactive}, wantRevokes: 1},
		{name: "active user confirmed active", startActive: true, req: grpcservices.UserUpdateRequest{IsActive: &active}},
		{name: "unrelated field on an active user", startActive: true, req: grpcservices.UserUpdateRequest{Note: &note}},
		{name: "unrelated field on an inactive user", startActive: false, req: grpcservices.UserUpdateRequest{Note: &note}},
		{name: "inactive user reactivated", startActive: false, req: grpcservices.UserUpdateRequest{IsActive: &active}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			users, userID := oneUserStore(t)
			if !tt.startActive {
				require.NoError(t, users.Update(testutil.TestContext(), &models.User{ID: userID, Email: sessionTestEmail}))
			}
			revoker := &countingRevoker{}
			admin := NewUserAdminService(users, revoker, newLoginFailures(), newTestLogger())

			_, err := admin.Update(testutil.TestContext(), userID, &tt.req)

			require.NoError(t, err)
			require.Equal(t, tt.wantRevokes, revoker.calls)
		})
	}
}

func TestUpdate_ReportsADeactivationRevocationFailure(t *testing.T) {
	ctx := testutil.TestContext()
	users, userID := oneUserStore(t)
	tokens := newRefreshTokenMemory(users)
	tokens.revokeErr = errSessionRevokeUnavailable
	admin := NewUserAdminService(users, tokens, newLoginFailures(), newTestLogger())
	inactive := !sessionTestUserActive

	_, err := admin.Update(ctx, userID, &grpcservices.UserUpdateRequest{IsActive: &inactive})

	require.ErrorIs(t, err, errSessionRevokeUnavailable)
}

// countingLookups counts how often the account is loaded; its password hash is
// only ever computed after a lookup.
func countingLookups(users *mockUserStore) *int {
	lookups := 0
	load := users.getByEmailFn
	users.getByEmailFn = func(ctx context.Context, email string) (*models.User, error) {
		lookups++
		return load(ctx, email)
	}
	return &lookups
}

func TestLogin_RefusesTheAttemptAfterTheLimitWithoutHashingThePassword(t *testing.T) {
	ctx := testutil.TestContext()
	users, _ := oneUserStore(t)
	lookups := countingLookups(users)
	login := sessionAuthService(users, newRefreshTokenMemory(users))

	for i := 0; i < config.DefaultAuthLoginLockoutMaxFailures; i++ {
		_, err := login.Login(ctx, sessionTestEmail, sessionTestWrongPassword)
		require.ErrorIs(t, err, auth.ErrInvalidCredentials)
	}
	before := *lookups

	_, err := login.Login(ctx, sessionTestEmail, sessionTestOldPassword)

	require.ErrorIs(t, err, auth.ErrTooManyLoginAttempts, "even the right password is refused while locked")
	require.Equal(t, before, *lookups, "a locked account is never loaded, so its password is never hashed")
}

func TestLogin_ASuccessfulSignInClearsEarlierFailures(t *testing.T) {
	ctx := testutil.TestContext()
	users, _ := oneUserStore(t)
	login := sessionAuthService(users, newRefreshTokenMemory(users))

	for i := 0; i < config.DefaultAuthLoginLockoutMaxFailures-1; i++ {
		_, _ = login.Login(ctx, sessionTestEmail, sessionTestWrongPassword)
	}
	_, err := login.Login(ctx, sessionTestEmail, sessionTestOldPassword)
	require.NoError(t, err)

	_, err = login.Login(ctx, sessionTestEmail, sessionTestWrongPassword)
	require.ErrorIs(t, err, auth.ErrInvalidCredentials, "the counter restarted after the successful sign-in")
}

func TestLogin_FailuresCountPerAccount(t *testing.T) {
	ctx := testutil.TestContext()
	users, _ := oneUserStore(t)
	login := sessionAuthService(users, newRefreshTokenMemory(users))

	for i := 0; i < config.DefaultAuthLoginLockoutMaxFailures; i++ {
		_, _ = login.Login(ctx, "someone-else@example.com", sessionTestWrongPassword)
	}

	_, err := login.Login(ctx, sessionTestEmail, sessionTestOldPassword)
	require.NoError(t, err)
}

func TestLogin_ALockedAttackerAddressDoesNotLockTheOwnersAddress(t *testing.T) {
	users, _ := oneUserStore(t)
	login := sessionAuthService(users, newRefreshTokenMemory(users))

	for i := 0; i < config.DefaultAuthLoginLockoutMaxFailures; i++ {
		_, err := login.Login(fromClient(sessionTestAttacker), sessionTestEmail, sessionTestWrongPassword)
		require.ErrorIs(t, err, auth.ErrInvalidCredentials)
	}
	_, err := login.Login(fromClient(sessionTestAttacker), sessionTestEmail, sessionTestOldPassword)
	require.ErrorIs(t, err, auth.ErrTooManyLoginAttempts, "the guessing address is locked")

	_, err = login.Login(fromClient(sessionTestOwner), sessionTestEmail, sessionTestOldPassword)
	require.NoError(t, err, "the owner signs in from their own address")
}

func TestLogin_ParallelWrongPasswordsNeverExceedTheLimit(t *testing.T) {
	users, _ := oneUserStore(t)
	var lookups atomic.Int32
	load := users.getByEmailFn
	users.getByEmailFn = func(ctx context.Context, email string) (*models.User, error) {
		lookups.Add(1)
		return load(ctx, email)
	}
	login := sessionAuthService(users, newRefreshTokenMemory(users))

	var wg sync.WaitGroup
	for i := 0; i < sessionTestParallelLogin; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = login.Login(fromClient(sessionTestAttacker), sessionTestEmail, sessionTestWrongPassword)
		}()
	}
	wg.Wait()

	require.EqualValues(t, config.DefaultAuthLoginLockoutMaxFailures, lookups.Load(),
		"exactly the limit of passwords is checked, however many arrive at once")
}

func TestUpdatePassword_ClearsTheAccountsLoginFailures(t *testing.T) {
	users, userID := oneUserStore(t)
	tokens := newRefreshTokenMemory(users)
	failures := newLoginFailures()
	login := sessionAuthServiceWith(users, tokens, failures)
	admin := NewUserAdminService(users, tokens, failures, newTestLogger())
	for i := 0; i < config.DefaultAuthLoginLockoutMaxFailures; i++ {
		_, _ = login.Login(fromClient(sessionTestOwner), sessionTestEmail, sessionTestWrongPassword)
	}

	require.NoError(t, admin.UpdatePassword(testutil.TestContext(), userID, sessionTestNewPassword))

	_, err := login.Login(fromClient(sessionTestOwner), sessionTestEmail, sessionTestNewPassword)
	require.NoError(t, err, "the reset password works at once from the address that was locked")
}

// unavailableAttempts answers every call with an error, as Redis does while it is down.
type unavailableAttempts struct{}

func (unavailableAttempts) ReserveAttempt(context.Context, string, string, auth.LoginLimits) (bool, error) {
	return false, errAttemptStoreUnavailable
}

func (unavailableAttempts) ReleaseAttempt(context.Context, string, string) error {
	return errAttemptStoreUnavailable
}

func (unavailableAttempts) RecordSuccess(context.Context, string, string) error {
	return errAttemptStoreUnavailable
}

func (unavailableAttempts) ResetAccount(context.Context, string) error {
	return errAttemptStoreUnavailable
}

func TestUpdatePassword_ChangesThePasswordWhenTheAttemptStoreIsDown(t *testing.T) {
	users, userID := oneUserStore(t)
	tokens := newRefreshTokenMemory(users)
	admin := NewUserAdminService(users, tokens, unavailableAttempts{}, newTestLogger())

	require.NoError(t, admin.UpdatePassword(testutil.TestContext(), userID, sessionTestNewPassword),
		"the password and the revoked sessions are committed, so the reset is not reported as failed")

	login := sessionAuthService(users, tokens)
	_, err := login.Login(fromClient(sessionTestOwner), sessionTestEmail, sessionTestNewPassword)
	require.NoError(t, err, "the new password is in place")
}

func TestLogin_RefusesSignInWhenTheAttemptStoreIsDown(t *testing.T) {
	users, _ := oneUserStore(t)
	login := sessionAuthServiceWith(users, newRefreshTokenMemory(users), unavailableAttempts{})

	_, err := login.Login(fromClient(sessionTestOwner), sessionTestEmail, sessionTestOldPassword)
	require.ErrorIs(t, err, errAttemptStoreUnavailable, "without its counters sign-in fails closed")
}

// The owner signed in before from their usual address; an attacker spreading
// guesses over many addresses exhausts the account-wide limit, which stops
// every new address but not the owner's.
func TestLogin_TheOwnerSignsInFromAKnownAddressDuringADistributedAttack(t *testing.T) {
	users, _ := oneUserStore(t)
	login := sessionAuthService(users, newRefreshTokenMemory(users))
	_, err := login.Login(fromClient(sessionTestOwner), sessionTestEmail, sessionTestOldPassword)
	require.NoError(t, err)

	for i := 0; i < config.DefaultAuthLoginLockoutAccountMaxFailures; i++ {
		attacker := fmt.Sprintf("2001:db8:%x::/64", i)
		_, err := login.Login(fromClient(attacker), sessionTestEmail, sessionTestWrongPassword)
		require.ErrorIs(t, err, auth.ErrInvalidCredentials)
	}
	_, err = login.Login(fromClient("2001:db8:ffff::/64"), sessionTestEmail, sessionTestOldPassword)
	require.ErrorIs(t, err, auth.ErrTooManyLoginAttempts, "a new address is refused once the account-wide limit is spent")

	_, err = login.Login(fromClient(sessionTestOwner), sessionTestEmail, sessionTestOldPassword)
	require.NoError(t, err, "the owner's known address still signs in")
}

func TestLogin_ASuccessDoesNotUnlockAnotherAddress(t *testing.T) {
	users, _ := oneUserStore(t)
	login := sessionAuthService(users, newRefreshTokenMemory(users))
	for i := 0; i < config.DefaultAuthLoginLockoutMaxFailures; i++ {
		_, _ = login.Login(fromClient(sessionTestAttacker), sessionTestEmail, sessionTestWrongPassword)
	}

	_, err := login.Login(fromClient(sessionTestOwner), sessionTestEmail, sessionTestOldPassword)
	require.NoError(t, err)

	_, err = login.Login(fromClient(sessionTestAttacker), sessionTestEmail, sessionTestOldPassword)
	require.ErrorIs(t, err, auth.ErrTooManyLoginAttempts, "the owner's sign-in leaves the guessing address locked")
}

func TestDelete_RevokesTheUsersSessions(t *testing.T) {
	ctx := testutil.TestContext()
	users, userID := oneUserStore(t)
	tokens := newRefreshTokenMemory(users)
	login := sessionAuthService(users, tokens)
	admin := NewUserAdminService(users, tokens, newLoginFailures(), newTestLogger())
	session, err := login.Login(ctx, sessionTestEmail, sessionTestOldPassword)
	require.NoError(t, err)

	require.NoError(t, admin.Delete(ctx, userID))

	stored, err := tokens.GetByHash(ctx, auth.HashRefreshToken(session.Tokens.RefreshToken))
	require.NoError(t, err)
	require.True(t, stored.IsRevoked())
}

func TestRefreshTokens_RefusesADeactivatedUserWithALiveToken(t *testing.T) {
	ctx := testutil.TestContext()
	users, _ := oneUserStore(t)
	tokens := newRefreshTokenMemory(users)
	login := sessionAuthService(users, tokens)
	session, err := login.Login(ctx, sessionTestEmail, sessionTestOldPassword)
	require.NoError(t, err)
	inactive, err := users.GetByID(ctx, uuid.Nil)
	require.NoError(t, err)
	inactive.IsActive = !sessionTestUserActive
	require.NoError(t, users.Update(ctx, inactive))

	_, err = login.RefreshTokens(ctx, session.Tokens.RefreshToken)

	require.ErrorIs(t, err, auth.ErrUserNotActive)
}

func TestDelete_ASessionRevocationFailureIsADeleteFailure(t *testing.T) {
	users, userID := oneUserStore(t)
	tokens := newRefreshTokenMemory(users)
	tokens.revokeErr = errSessionRevokeUnavailable
	admin := NewUserAdminService(users, tokens, newLoginFailures(), newTestLogger())

	err := admin.Delete(testutil.TestContext(), userID)
	require.ErrorIs(t, err, ErrUserDeleteFailed)
	require.NotErrorIs(t, err, auth.ErrPasswordChangedSessionsKept, "no password was changed")
}

// An edit that lost a race re-reads the user, so it never undoes a
// deactivation made meanwhile.
func TestUpdate_AnEditNeverUndoesAChangeMadeMeanwhile(t *testing.T) {
	users, userID := oneUserStore(t)
	update := users.updateFn
	raced := false
	users.updateFn = func(ctx context.Context, edited *models.User) error {
		if !raced {
			raced = true
			deactivated := *edited
			deactivated.IsActive = false
			deactivated.Note = nil
			if err := update(ctx, &deactivated); err != nil {
				return err
			}
			return storage.ErrUserChangedConcurrently
		}
		return update(ctx, edited)
	}
	admin := NewUserAdminService(users, newRefreshTokenMemory(users), newLoginFailures(), newTestLogger())
	note := "edited note"

	got, err := admin.Update(testutil.TestContext(), userID, &grpcservices.UserUpdateRequest{Note: &note})
	require.NoError(t, err)
	assert.False(t, got.IsActive, "the deactivation made meanwhile stays")
	require.NotNil(t, got.Note)
	assert.Equal(t, note, *got.Note)
}
