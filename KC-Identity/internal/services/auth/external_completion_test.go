package auth

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// Identity-provider fixtures for the external login completion tests.
const (
	completionCode       = "authorization-code"
	completionState      = "state-token"
	completionEmail      = "sso@example.com"
	completionOtherEmail = "elsewhere@example.com"
	completionSubject    = "idp-subject-1"
	completionOtherSub   = "idp-subject-2"
	completionAccessTTL  = int64(900)
	completionAccessJWT  = "issued-access-token"
	completionProviderOn = true
	completionVerified   = true
)

// oneStateStore returns the stored state of one provider for any key.
type oneStateStore struct{ state []byte }

func stateFor(t *testing.T, provider string) *oneStateStore {
	t.Helper()
	encoded, err := json.Marshal(State{Provider: provider, CreatedAt: time.Now().Unix()})
	require.NoError(t, err)
	return &oneStateStore{state: encoded}
}

func (s *oneStateStore) StoreState(context.Context, string, []byte, time.Duration) error { return nil }
func (s *oneStateStore) GetState(context.Context, string) ([]byte, error)                { return s.state, nil }
func (s *oneStateStore) DeleteState(context.Context, string) error                       { return nil }

// fixedOIDC answers every exchange with the same ID-token claims.
type fixedOIDC struct {
	OIDCClient
	claims OIDCClaims
}

func (f *fixedOIDC) ExchangeCode(context.Context, string) (*OIDCTokenResponse, error) {
	return &OIDCTokenResponse{}, nil
}

func (f *fixedOIDC) ValidateIDToken(context.Context, string, string) (*OIDCClaims, map[string]any, error) {
	claims := f.claims
	return &claims, map[string]any{}, nil
}

// fixedOAuth2 answers every exchange with the same user info.
type fixedOAuth2 struct {
	OAuth2Client
	info OAuth2UserInfo
}

func (f *fixedOAuth2) ExchangeCode(context.Context, string, string) (*OAuth2TokenResponse, error) {
	return &OAuth2TokenResponse{}, nil
}

func (f *fixedOAuth2) GetUserInfo(context.Context, string) (*OAuth2UserInfo, error) {
	info := f.info
	return &info, nil
}

var errLookupUnavailable = errors.New("user store unavailable")

// accountBook holds local accounts by id; lookups return copies so only
// Update and Create change what is stored.
type accountBook struct {
	byID           map[uuid.UUID]models.User
	updates        int
	lookupErr      error
	emailLookupErr error
}

func newAccountBook(users ...models.User) *accountBook {
	book := &accountBook{byID: map[uuid.UUID]models.User{}}
	for _, user := range users {
		book.byID[user.ID] = user
	}
	return book
}

func (b *accountBook) find(match func(models.User) bool) (*models.User, error) {
	for _, user := range b.byID {
		if match(user) {
			copied := user
			return &copied, nil
		}
	}
	return nil, storage.ErrRecordNotFound
}

func (b *accountBook) GetByID(_ context.Context, id uuid.UUID) (*models.User, error) {
	return b.find(func(u models.User) bool { return u.ID == id })
}

func (b *accountBook) GetByEmail(_ context.Context, email string) (*models.User, error) {
	if b.emailLookupErr != nil {
		return nil, b.emailLookupErr
	}
	return b.find(func(u models.User) bool { return u.Email == email })
}

func (b *accountBook) GetByExternalIdentity(_ context.Context, provider, subject string) (*models.User, error) {
	return b.find(func(u models.User) bool {
		return u.ExternalID != nil && *u.ExternalID == subject &&
			u.ExternalProviderType != nil && *u.ExternalProviderType == provider
	})
}

func (b *accountBook) GetByUnrecordedExternalLink(_ context.Context, subject string) (*models.User, error) {
	if b.lookupErr != nil {
		return nil, b.lookupErr
	}
	return b.find(func(u models.User) bool {
		return u.ExternalID != nil && *u.ExternalID == subject && u.ExternalProviderType == nil
	})
}

func (b *accountBook) SetPasswordHash(context.Context, uuid.UUID, string) error { return nil }

func (b *accountBook) Create(_ context.Context, user *models.User) error {
	b.byID[user.ID] = *user
	return nil
}

func (b *accountBook) LinkExternalIdentity(_ context.Context, userID uuid.UUID, provider, subject string) error {
	user, ok := b.byID[userID]
	if !ok || !user.IsActive {
		return storage.ErrUserInactive
	}
	b.updates++
	user.ExternalID = &subject
	user.ExternalProviderType = &provider
	b.byID[userID] = user
	return nil
}

type oneMembership struct{}

func (oneMembership) ListUserMemberships(context.Context, uuid.UUID) ([]*models.OrganizationMembershipWithOrg, error) {
	return []*models.OrganizationMembershipWithOrg{{OrgID: uuid.New(), Role: models.OrganizationRoleMember}}, nil
}

type fixedAccessIssuer struct{}

func (fixedAccessIssuer) IssueAccessToken(uuid.UUID, *uuid.UUID) (string, error) {
	return completionAccessJWT, nil
}
func (fixedAccessIssuer) GetAccessTTL() int64 { return completionAccessTTL }

// completionService completes OIDC with claims and OAuth2 with info against book.
func completionService(t *testing.T, book *accountBook, claims OIDCClaims, info OAuth2UserInfo) *ExternalAuthService {
	t.Helper()
	return NewExternalAuthService(
		&fixedOIDC{claims: claims}, &fixedOAuth2{info: info},
		stateFor(t, ProviderOIDC), stateFor(t, ProviderOAuth2),
		book, oneMembership{}, fixedAccessIssuer{}, nil, nil,
		ExternalAuthServiceConfig{OIDCEnabled: completionProviderOn, OAuth2Enabled: completionProviderOn},
		logger.NewNop(),
	)
}

func verifiedClaims(sub string) OIDCClaims {
	return OIDCClaims{Sub: sub, Email: completionEmail, EmailVerified: completionVerified}
}

func verifiedInfo(sub string) OAuth2UserInfo {
	return OAuth2UserInfo{Sub: sub, Email: completionEmail, EmailVerified: completionVerified}
}

// linkedAccount is an account linked to sub at provider; an empty provider
// is a link stored before the provider was recorded.
func linkedAccount(provider, sub string, active bool) models.User {
	account := models.User{ID: uuid.New(), Email: completionEmail, ExternalID: &sub, IsActive: active}
	if provider != "" {
		account.ExternalProviderType = &provider
	}
	return account
}

// legacyLink is a link stored before the provider was recorded.
const legacyLink = ""

func sameAccount(account models.User) func(string) models.User {
	return func(string) models.User { return account }
}

func TestCompleteExternalLogin_RefusesADeactivatedAccount(t *testing.T) {
	ctx := testutil.TestContext()

	inactive := linkedAccount(ProviderOIDC, completionSubject, false)
	svc := completionService(t, newAccountBook(inactive), verifiedClaims(completionSubject), verifiedInfo(completionSubject))
	_, err := svc.CompleteOIDCLogin(ctx, completionCode, completionState)
	require.ErrorIs(t, err, ErrUserNotActive, "OIDC")

	inactive = linkedAccount(ProviderOAuth2, completionSubject, false)
	svc = completionService(t, newAccountBook(inactive), verifiedClaims(completionSubject), verifiedInfo(completionSubject))
	_, err = svc.CompleteOAuth2Login(ctx, completionCode, completionState)
	require.ErrorIs(t, err, ErrUserNotActive, "OAuth2")
}

// completer runs one provider's login completion.
type completer struct {
	name     string
	complete func(*ExternalAuthService) error
}

func providers() []completer {
	return []completer{
		{name: ProviderOIDC, complete: func(s *ExternalAuthService) error {
			_, err := s.CompleteOIDCLogin(testutil.TestContext(), completionCode, completionState)
			return err
		}},
		{name: ProviderOAuth2, complete: func(s *ExternalAuthService) error {
			_, err := s.CompleteOAuth2Login(testutil.TestContext(), completionCode, completionState)
			return err
		}},
	}
}

// signInAs completes each provider, against the account accountFor gives for
// it, for an identity asserting sub, completionEmail and verified.
func signInAs(t *testing.T, accountFor func(provider string) models.User, sub string, verified, assumeVerified bool) map[string]struct {
	err    error
	stored models.User
} {
	t.Helper()
	results := map[string]struct {
		err    error
		stored models.User
	}{}
	for _, provider := range providers() {
		account := accountFor(provider.name)
		book := newAccountBook(account)
		claims, info := verifiedClaims(sub), verifiedInfo(sub)
		claims.EmailVerified, info.EmailVerified = verified, verified
		svc := NewExternalAuthService(
			&fixedOIDC{claims: claims}, &fixedOAuth2{info: info},
			stateFor(t, ProviderOIDC), stateFor(t, ProviderOAuth2),
			book, oneMembership{}, fixedAccessIssuer{}, nil, nil,
			ExternalAuthServiceConfig{
				OIDCEnabled: completionProviderOn, OAuth2Enabled: completionProviderOn,
				OIDCAssumeVerified: assumeVerified, OAuth2AssumeVerified: assumeVerified,
			},
			logger.NewNop(),
		)
		err := provider.complete(svc)
		results[provider.name] = struct {
			err    error
			stored models.User
		}{err: err, stored: book.byID[account.ID]}
	}
	return results
}

func providerOf(user models.User) string {
	if user.ExternalProviderType == nil {
		return ""
	}
	return *user.ExternalProviderType
}

func externalIDOf(user models.User) string {
	if user.ExternalID == nil {
		return ""
	}
	return *user.ExternalID
}

func TestExternalLogin_NeverLinksAnAdminByEmail(t *testing.T) {
	linkedElsewhere := linkedAccount(ProviderOIDC, completionOtherSub, true)
	linkedElsewhere.IsAdmin = true
	unlinked := models.User{ID: uuid.New(), Email: completionEmail, IsActive: true, IsAdmin: true}

	for name, admin := range map[string]models.User{"linked to another identity": linkedElsewhere, "unlinked": unlinked} {
		for provider, got := range signInAs(t, sameAccount(admin), completionSubject, completionVerified, false) {
			require.Error(t, got.err, "%s admin via %s", name, provider)
			require.Equal(t, externalIDOf(admin), externalIDOf(got.stored), "%s admin via %s keeps its identity", name, provider)
		}
	}
}

func TestExternalLogin_RefusesAnAccountLinkedToAnotherIdentity(t *testing.T) {
	account := linkedAccount(ProviderOIDC, completionOtherSub, true)

	for provider, got := range signInAs(t, sameAccount(account), completionSubject, completionVerified, false) {
		require.ErrorIs(t, got.err, ErrExternalIdentityConflict, provider)
		require.Equal(t, completionOtherSub, externalIDOf(got.stored), provider)
	}
}

func TestExternalLogin_LinksAVerifiedUnlinkedAccount(t *testing.T) {
	account := models.User{ID: uuid.New(), Email: completionEmail, IsActive: true}

	for provider, got := range signInAs(t, sameAccount(account), completionSubject, completionVerified, false) {
		require.NoError(t, got.err, provider)
		require.Equal(t, completionSubject, externalIDOf(got.stored), provider)
		require.Equal(t, provider, providerOf(got.stored), provider)
	}
}

// Whoever registered a password account on an email nobody confirmed could
// be someone else; linking it would hand them the provider user's account.
func TestExternalLogin_NeverLinksAPasswordAccountOnAnUnconfirmedEmail(t *testing.T) {
	hash := "registered-by-someone"
	unconfirmed := models.User{ID: uuid.New(), Email: completionEmail, IsActive: true, PasswordHash: &hash}
	confirmed := unconfirmed
	confirmed.ID = uuid.New()
	confirmed.EmailVerified = true

	for provider, got := range signInAs(t, sameAccount(unconfirmed), completionSubject, completionVerified, false) {
		require.ErrorIs(t, got.err, ErrExternalIdentityLinkRefused, provider)
		require.Empty(t, externalIDOf(got.stored), provider)
	}
	for provider, got := range signInAs(t, sameAccount(confirmed), completionSubject, completionVerified, false) {
		require.NoError(t, got.err, "a confirmed email links via %s", provider)
		require.Equal(t, completionSubject, externalIDOf(got.stored), provider)
	}
}

func TestExternalLogin_LinkingNeedsAVerifiedEmailEvenWhenAssumed(t *testing.T) {
	account := models.User{ID: uuid.New(), Email: completionEmail, IsActive: true}

	for provider, got := range signInAs(t, sameAccount(account), completionSubject, !completionVerified, true) {
		require.ErrorIs(t, got.err, ErrEmailNotVerified, provider)
		require.Empty(t, externalIDOf(got.stored), provider)
	}
}

func TestExternalLogin_AnAlreadyLinkedAccountSignsIn(t *testing.T) {
	linkedHere := func(provider string) models.User { return linkedAccount(provider, completionSubject, true) }

	for provider, got := range signInAs(t, linkedHere, completionSubject, !completionVerified, true) {
		require.NoError(t, got.err, provider)
	}
}

func TestExternalLogin_AnIdentityWithoutASubjectIsNeverLinked(t *testing.T) {
	empty := ""
	for name, account := range map[string]models.User{
		"unlinked":          {ID: uuid.New(), Email: completionEmail, IsActive: true},
		"empty external id": {ID: uuid.New(), Email: completionEmail, IsActive: true, ExternalID: &empty},
	} {
		for provider, got := range signInAs(t, sameAccount(account), "", completionVerified, false) {
			require.ErrorIs(t, got.err, ErrExternalIdentityLinkRefused, "%s via %s", name, provider)
		}
	}
}

// otherProvider is the provider that is not p.
func otherProvider(p string) string {
	if p == ProviderOIDC {
		return ProviderOAuth2
	}
	return ProviderOIDC
}

func TestExternalLogin_TheSameSubjectFromAnotherProviderDoesNotSignIn(t *testing.T) {
	linkedElsewhere := func(provider string) models.User {
		return linkedAccount(otherProvider(provider), completionSubject, true)
	}
	for provider, got := range signInAs(t, linkedElsewhere, completionSubject, completionVerified, false) {
		require.ErrorIs(t, got.err, ErrExternalIdentityConflict, "same email via %s", provider)
		require.Equal(t, otherProvider(provider), providerOf(got.stored), provider)
	}

	elsewhereByOtherEmail := func(provider string) models.User {
		account := linkedElsewhere(provider)
		account.Email = completionOtherEmail
		return account
	}
	for provider, got := range signInAs(t, elsewhereByOtherEmail, completionSubject, completionVerified, false) {
		require.ErrorIs(t, got.err, ErrRegistrationDisabled, "other email via %s", provider)
	}
}

func TestExternalLogin_TheSameProviderAndSubjectSignsInWhateverTheEmail(t *testing.T) {
	linkedHere := func(provider string) models.User {
		account := linkedAccount(provider, completionSubject, true)
		account.Email = completionOtherEmail
		return account
	}
	for provider, got := range signInAs(t, linkedHere, completionSubject, completionVerified, false) {
		require.NoError(t, got.err, provider)
	}
}

func TestExternalLogin_ALinkStoredWithoutItsProviderIsAdoptedOnAProvenMatch(t *testing.T) {
	legacy := linkedAccount(legacyLink, completionSubject, true)
	for provider, got := range signInAs(t, sameAccount(legacy), completionSubject, completionVerified, false) {
		require.NoError(t, got.err, provider)
		require.Equal(t, provider, providerOf(got.stored), "the link records %s", provider)
		require.Equal(t, completionSubject, externalIDOf(got.stored), provider)
	}

	for provider, got := range signInAs(t, sameAccount(legacy), completionSubject, !completionVerified, true) {
		require.ErrorIs(t, got.err, ErrEmailNotVerified, "unverified email via %s", provider)
		require.Empty(t, providerOf(got.stored), provider)
	}

}

// A link stored without its provider is found by its subject before any
// email lookup, so a refusal never ends in a second account for the person.
func TestExternalLogin_ALinkStoredWithoutItsProviderIsNeverDuplicated(t *testing.T) {
	legacyOtherEmail := linkedAccount(legacyLink, completionSubject, true)
	legacyOtherEmail.Email = completionOtherEmail
	legacyAdmin := linkedAccount(legacyLink, completionSubject, true)
	legacyAdmin.IsAdmin = true
	legacyUnconfirmedPassword := linkedAccount(legacyLink, completionSubject, true)
	unconfirmedHash := "pbkdf2-hash"
	legacyUnconfirmedPassword.PasswordHash = &unconfirmedHash

	for name, legacy := range map[string]models.User{
		"another email than the provider asserts":         legacyOtherEmail,
		"an administrator":                                legacyAdmin,
		"a password account whose email nobody confirmed": legacyUnconfirmedPassword,
	} {
		for _, provider := range providers() {
			book := newAccountBook(legacy)
			svc := registeringService(t, book)

			err := provider.complete(svc)

			require.ErrorIs(t, err, ErrExternalIdentityLinkRefused, "%s via %s", name, provider.name)
			require.Len(t, book.byID, 1, "%s via %s: no second account is created", name, provider.name)
			require.Empty(t, providerOf(book.byID[legacy.ID]), "%s via %s: the link stays unrecorded", name, provider.name)
		}
	}
}

func TestExternalLogin_AFailedLookupNeverCreatesAnAccount(t *testing.T) {
	for _, provider := range providers() {
		for name, failLookup := range map[string]func(*accountBook){
			"the link lookup":  func(b *accountBook) { b.lookupErr = errLookupUnavailable },
			"the email lookup": func(b *accountBook) { b.emailLookupErr = errLookupUnavailable },
		} {
			book := newAccountBook()
			failLookup(book)
			svc := registeringService(t, book)

			require.ErrorIs(t, provider.complete(svc), errLookupUnavailable, "%s via %s", name, provider.name)
			require.Empty(t, book.byID, "%s via %s", name, provider.name)
		}
	}
}

// registeringService completes both providers with registration enabled.
func registeringService(t *testing.T, book *accountBook) *ExternalAuthService {
	t.Helper()
	return NewExternalAuthService(
		&fixedOIDC{claims: verifiedClaims(completionSubject)}, &fixedOAuth2{info: verifiedInfo(completionSubject)},
		stateFor(t, ProviderOIDC), stateFor(t, ProviderOAuth2),
		book, oneMembership{}, fixedAccessIssuer{}, nil, nil,
		ExternalAuthServiceConfig{
			OIDCEnabled: completionProviderOn, OAuth2Enabled: completionProviderOn,
			OIDCRegEnabled: completionProviderOn, OAuth2RegEnabled: completionProviderOn,
		},
		logger.NewNop(),
	)
}
