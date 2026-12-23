// Package auth provides external OIDC/OAuth2 authentication services.
package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-Identity/internal/services/grpcservices"
	"github.com/google/uuid"
)

// ============================================================================
// External Auth Constants
// ============================================================================

const (
	// ProviderOIDC identifies the OIDC provider in state storage and on linked accounts.
	ProviderOIDC = models.ExternalProviderOIDC

	// ProviderOAuth2 identifies the OAuth2 provider in state storage and on linked accounts.
	ProviderOAuth2 = models.ExternalProviderOAuth2

	// StateTokenLength is the length of generated state tokens (32 bytes).
	StateTokenLength = 32

	// NonceLength is the length of generated OIDC nonces (32 bytes).
	NonceLength = 32

	// RegistrationCallbackTimeout is the HTTP timeout for registration callbacks.
	RegistrationCallbackTimeout = 10 * time.Second

	// callbackStatusSuccessMin and callbackStatusSuccessMax bound the 2xx
	// status range for registration callbacks. Kept as plain integers so the
	// application service carries no net/http dependency.
	callbackStatusSuccessMin = 200
	callbackStatusSuccessMax = 300
)

// ============================================================================
// External Auth Log Messages
// ============================================================================

const (
	logExternalAuthInitiated        = "external.auth.initiated"
	logExternalAuthStateFailed      = "external.auth.state.failed"
	logExternalAuthStateInvalid     = "external.auth.state.invalid"
	logExternalAuthEmailNotVerified = "external.auth.email.not_verified"
	logExternalAuthRegDisabled      = "external.auth.registration.disabled"
	logExternalAuthUserCreateFailed = "external.auth.user.create.failed"
	logExternalAuthUserCreated      = "external.auth.user.created"
	logExternalAuthLinkFailed       = "external.auth.link.failed"
	logExternalAuthLinkRefused      = "external.auth.link.refused"
	logExternalAuthUserInactive     = "external.auth.user.inactive"
	logExternalAuthNoMemberships    = "external.auth.no_memberships"
	logExternalAuthSuccess          = "external.auth.success"
	logRegistrationCallbackFailed   = "external.auth.callback.failed"
	logRegistrationCallbackSuccess  = "external.auth.callback.success"

	// Registration-callback stages recorded on callback failure logs.
	callbackStageMarshal               = "marshal"
	callbackStageRequestSend           = "request_send"
	logExternalAuthEntropyFailed       = "external.auth.entropy.failed"
	logExternalAuthOrgResolutionFailed = "external.auth.org.resolution.failed"
	logExternalAuthOrgResolved         = "external.auth.org.resolved"
	logExternalAuthOrgNotInMemberships = "external.auth.org.not_in_memberships"

	// Reasons an account is not linked to the provider identity.
	reasonIdentityConflict = "identity_conflict"
	reasonNoSubject        = "no_subject"
	reasonAdminAccount     = "admin_account"
	reasonEmailNotVerified = "email_not_verified"
	reasonLocalUnconfirmed = "local_password_on_unconfirmed_email"
	reasonChangedSinceRead = "account_changed_since_read"
	reasonEmailMismatch    = "email_mismatch"
)

// RegistrationCallbackClient delivers a registration notification to the
// configured callback URL. The transport lives in an adapter; this service only
// decides what to send and how to report the outcome.
type RegistrationCallbackClient interface {
	Post(ctx context.Context, url string, payload []byte) (status int, err error)
}

// registrationCallbackPayload is the JSON payload sent to registration callback URLs.
type registrationCallbackPayload struct {
	UserID    string    `json:"user_id"`
	Email     string    `json:"email"`
	Provider  string    `json:"provider"`
	CreatedAt time.Time `json:"created_at"`
}

// ExternalAuthServiceConfig contains external auth service configuration.
type ExternalAuthServiceConfig struct {
	OIDCEnabled          bool
	OIDCLoginLabel       string
	OIDCLoginRedirect    bool
	OIDCStateTTL         time.Duration
	OIDCNonceTTL         time.Duration
	OIDCRegEnabled       bool
	OIDCAssumeVerified   bool
	OIDCRegCallbackURL   string
	OIDCExternalOrgClaim string
	OAuth2Enabled        bool
	OAuth2LoginLabel     string
	OAuth2LoginRedirect  bool
	OAuth2StateTTL       time.Duration
	OAuth2RegEnabled     bool
	OAuth2AssumeVerified bool
	OAuth2RegCallbackURL string
}

// ExternalAuthService implements the grpcservices.ExternalAuthService interface.
type ExternalAuthService struct {
	oidcClient           OIDCClient
	oauth2Client         OAuth2Client
	oidcStateStore       StateStore
	oauth2StateStore     StateStore
	userStore            ExternalUserStore
	membershipStore      OrganizationMembershipStore
	tokenIssuer          AccessTokenIssuer
	orgResolver          OrganizationResolver
	ceProvider           MembershipSynthesizer // nil in ECE
	oidcEnabled          bool
	oauth2Enabled        bool
	oidcStateTTL         time.Duration
	oidcNonceTTL         time.Duration
	oidcRegEnabled       bool
	oidcAssumeVerified   bool
	oidcRegCallbackURL   string
	oidcExternalOrgClaim string
	oauth2StateTTL       time.Duration
	oauth2RegEnabled     bool
	oauth2AssumeVerified bool
	oauth2RegCallbackURL string
	logger               logger.Logger
	callbackClient       RegistrationCallbackClient
	entropy              io.Reader
}

// Ensure ExternalAuthService implements grpcservices.ExternalAuthService interface.
var _ grpcservices.ExternalAuthService = (*ExternalAuthService)(nil)

// NewExternalAuthService creates a new external auth service.
func NewExternalAuthService(
	oidcClient OIDCClient,
	oauth2Client OAuth2Client,
	oidcStateStore StateStore,
	oauth2StateStore StateStore,
	userStore ExternalUserStore,
	membershipStore OrganizationMembershipStore,
	tokenIssuer AccessTokenIssuer,
	orgResolver OrganizationResolver,
	callbackClient RegistrationCallbackClient,
	cfg ExternalAuthServiceConfig,
	log logger.Logger,
) *ExternalAuthService {
	return &ExternalAuthService{
		oidcClient:           oidcClient,
		oauth2Client:         oauth2Client,
		oidcStateStore:       oidcStateStore,
		oauth2StateStore:     oauth2StateStore,
		userStore:            userStore,
		membershipStore:      membershipStore,
		tokenIssuer:          tokenIssuer,
		orgResolver:          orgResolver,
		oidcEnabled:          cfg.OIDCEnabled,
		oauth2Enabled:        cfg.OAuth2Enabled,
		oidcStateTTL:         cfg.OIDCStateTTL,
		oidcNonceTTL:         cfg.OIDCNonceTTL,
		oidcRegEnabled:       cfg.OIDCRegEnabled,
		oidcAssumeVerified:   cfg.OIDCAssumeVerified,
		oidcRegCallbackURL:   cfg.OIDCRegCallbackURL,
		oidcExternalOrgClaim: cfg.OIDCExternalOrgClaim,
		oauth2StateTTL:       cfg.OAuth2StateTTL,
		oauth2RegEnabled:     cfg.OAuth2RegEnabled,
		oauth2AssumeVerified: cfg.OAuth2AssumeVerified,
		oauth2RegCallbackURL: cfg.OAuth2RegCallbackURL,
		logger:               log,
		callbackClient:       callbackClient,
		entropy:              rand.Reader,
	}
}

// WithEntropy overrides the randomness source for state and nonce generation.
// Production keeps the crypto/rand default; tests inject failing readers.
func (s *ExternalAuthService) WithEntropy(r io.Reader) *ExternalAuthService {
	s.entropy = r
	return s
}

// WithCEProvider sets the CE default org provider for community edition.
func (s *ExternalAuthService) WithCEProvider(provider MembershipSynthesizer) *ExternalAuthService {
	s.ceProvider = provider
	return s
}

// extractClaimPath extracts a value from nested claims using dot notation.
func extractClaimPath(claims map[string]any, path string) string {
	if path == "" || claims == nil {
		return ""
	}

	parts := strings.Split(path, ".")
	current := claims

	for i, part := range parts {
		val, ok := current[part]
		if !ok {
			return ""
		}

		if i == len(parts)-1 {
			switch v := val.(type) {
			case string:
				return v
			case float64:
				return strconv.FormatFloat(v, 'f', -1, 64)
			default:
				return fmt.Sprintf("%v", v)
			}
		}

		nextMap, ok := val.(map[string]any)
		if !ok {
			return ""
		}
		current = nextMap
	}
	return ""
}

// InitiateOIDCLogin generates authorization URL and stores state with nonce.
func (s *ExternalAuthService) InitiateOIDCLogin(ctx context.Context) (string, error) {
	if !s.oidcEnabled {
		return "", ErrOIDCProviderDisabled
	}

	state, err := s.generateSecureToken(StateTokenLength)
	if err != nil {
		s.logger.ErrorContext(ctx, logExternalAuthEntropyFailed, logger.FieldError, err)
		return "", err
	}
	nonce, err := s.generateSecureToken(NonceLength)
	if err != nil {
		s.logger.ErrorContext(ctx, logExternalAuthEntropyFailed, logger.FieldError, err)
		return "", err
	}

	authState := State{
		Provider:  ProviderOIDC,
		CreatedAt: time.Now().Unix(),
		Nonce:     nonce,
	}

	stateJSON, err := json.Marshal(authState)
	if err != nil {
		return "", err
	}

	if err := s.oidcStateStore.StoreState(ctx, state, stateJSON, s.oidcStateTTL); err != nil {
		s.logger.ErrorContext(ctx, logExternalAuthStateFailed, logger.FieldError, err)
		return "", ErrRedisUnavailable
	}

	authURL := s.oidcClient.GetAuthorizationURL(state, nonce)

	s.logger.InfoContext(ctx, logExternalAuthInitiated, logger.FieldProvider, ProviderOIDC)
	return authURL, nil
}

// CompleteOIDCLogin exchanges code for tokens and creates local session.
func (s *ExternalAuthService) CompleteOIDCLogin(ctx context.Context, code, state string) (*grpcservices.AuthLoginResult, error) {
	if !s.oidcEnabled {
		return nil, ErrOIDCProviderDisabled
	}

	stateJSON, err := s.oidcStateStore.GetState(ctx, state)
	if err != nil {
		s.logger.WarnContext(ctx, logExternalAuthStateInvalid, logger.FieldError, err)
		return nil, ErrStateNotFound
	}

	var authState State
	if err := json.Unmarshal(stateJSON, &authState); err != nil {
		return nil, ErrInvalidState
	}

	if authState.Provider != ProviderOIDC {
		return nil, ErrInvalidState
	}

	tokenResp, err := s.oidcClient.ExchangeCode(ctx, code)
	if err != nil {
		return nil, ErrTokenExchangeFailed
	}

	claims, rawClaims, err := s.oidcClient.ValidateIDToken(ctx, tokenResp.IDToken, authState.Nonce)
	if err != nil {
		return nil, ErrIDTokenInvalid
	}

	// Extract and resolve external org claim if configured
	var resolvedOrgID uuid.UUID
	if s.oidcExternalOrgClaim != "" && s.orgResolver != nil {
		externalOrgValue := extractClaimPath(rawClaims, s.oidcExternalOrgClaim)
		if externalOrgValue != "" {
			orgID, err := s.orgResolver.ResolveOrgByExternalID(ctx, externalOrgValue)
			if err != nil {
				s.logger.WarnContext(ctx, logExternalAuthOrgResolutionFailed,
					logger.FieldExternalOrgValue, externalOrgValue, logger.FieldError, err)
				return nil, ErrOrgResolutionFailed
			}
			if orgID != uuid.Nil {
				resolvedOrgID = orgID
				s.logger.InfoContext(ctx, logExternalAuthOrgResolved,
					logger.FieldExternalOrgValue, externalOrgValue, logger.FieldResolvedOrgID, orgID.String())
			}
		}
	}

	if !s.oidcAssumeVerified && !claims.EmailVerified {
		s.logger.WarnContext(ctx, logExternalAuthEmailNotVerified, logger.FieldEmail, claims.Email)
		return nil, ErrEmailNotVerified
	}

	user, err := s.findOrCreateExternalUser(ctx,
		externalIdentity{provider: ProviderOIDC, subject: claims.Sub, email: claims.Email, emailVerified: claims.EmailVerified},
		externalRegistration{enabled: s.oidcRegEnabled, callbackURL: s.oidcRegCallbackURL})
	if err != nil {
		return nil, err
	}

	return s.issueLocalTokensWithOrg(ctx, user, resolvedOrgID)
}

// InitiateOAuth2Login generates authorization URL and stores state with PKCE verifier.
func (s *ExternalAuthService) InitiateOAuth2Login(ctx context.Context) (string, error) {
	if !s.oauth2Enabled {
		return "", ErrOAuth2ProviderDisabled
	}

	state, err := s.generateSecureToken(StateTokenLength)
	if err != nil {
		s.logger.ErrorContext(ctx, logExternalAuthEntropyFailed, logger.FieldError, err)
		return "", err
	}
	authURL, codeVerifier, err := s.oauth2Client.GetAuthorizationURL(state)
	if err != nil {
		s.logger.ErrorContext(ctx, logExternalAuthEntropyFailed, logger.FieldError, err)
		return "", err
	}

	authState := State{
		Provider:     ProviderOAuth2,
		CreatedAt:    time.Now().Unix(),
		CodeVerifier: codeVerifier,
	}

	stateJSON, err := json.Marshal(authState)
	if err != nil {
		return "", err
	}

	if err := s.oauth2StateStore.StoreState(ctx, state, stateJSON, s.oauth2StateTTL); err != nil {
		s.logger.ErrorContext(ctx, logExternalAuthStateFailed, logger.FieldError, err)
		return "", ErrRedisUnavailable
	}

	s.logger.InfoContext(ctx, logExternalAuthInitiated, logger.FieldProvider, ProviderOAuth2)
	return authURL, nil
}

// CompleteOAuth2Login exchanges code for tokens and creates local session.
func (s *ExternalAuthService) CompleteOAuth2Login(ctx context.Context, code, state string) (*grpcservices.AuthLoginResult, error) {
	if !s.oauth2Enabled {
		return nil, ErrOAuth2ProviderDisabled
	}

	stateJSON, err := s.oauth2StateStore.GetState(ctx, state)
	if err != nil {
		s.logger.WarnContext(ctx, logExternalAuthStateInvalid, logger.FieldError, err)
		return nil, ErrStateNotFound
	}

	var authState State
	if err := json.Unmarshal(stateJSON, &authState); err != nil {
		return nil, ErrInvalidState
	}

	if authState.Provider != ProviderOAuth2 {
		return nil, ErrInvalidState
	}

	tokenResp, err := s.oauth2Client.ExchangeCode(ctx, code, authState.CodeVerifier)
	if err != nil {
		return nil, ErrTokenExchangeFailed
	}

	userInfo, err := s.oauth2Client.GetUserInfo(ctx, tokenResp.AccessToken)
	if err != nil {
		return nil, ErrUserInfoFailed
	}

	if !s.oauth2AssumeVerified && !userInfo.EmailVerified {
		s.logger.WarnContext(ctx, logExternalAuthEmailNotVerified, logger.FieldEmail, userInfo.Email)
		return nil, ErrEmailNotVerified
	}

	subject := userInfo.Sub
	if subject == "" {
		subject = userInfo.ID
	}
	user, err := s.findOrCreateExternalUser(ctx,
		externalIdentity{provider: ProviderOAuth2, subject: subject, email: userInfo.Email, emailVerified: userInfo.EmailVerified},
		externalRegistration{enabled: s.oauth2RegEnabled, callbackURL: s.oauth2RegCallbackURL})
	if err != nil {
		return nil, err
	}

	return s.issueLocalTokensWithOrg(ctx, user, uuid.Nil)
}

// externalIdentity is what a provider asserts about the person signing in.
type externalIdentity struct {
	provider      string
	subject       string
	email         string
	emailVerified bool
}

// externalRegistration says whether a provider may create accounts, and whom to tell.
type externalRegistration struct {
	enabled     bool
	callbackURL string
}

// findOrCreateExternalUser returns the account linked to the identity,
// completes a link stored without its provider, links the account with its
// email, or creates one when registration allows it.
func (s *ExternalAuthService) findOrCreateExternalUser(ctx context.Context, identity externalIdentity, registration externalRegistration) (*models.User, error) {
	identity.email = NormalizeEmail(identity.email)

	if identity.subject != "" {
		linked, found, err := s.accountLinkedTo(ctx, identity)
		if err != nil || found {
			return linked, err
		}
	}

	user, err := s.userStore.GetByEmail(ctx, identity.email)
	found, err := s.foundAccount(ctx, user, err)
	if err != nil {
		return nil, err
	}
	if found {
		if err := s.refuseInactive(ctx, user); err != nil {
			return nil, err
		}
		if err := s.linkExternalIdentity(ctx, user, identity); err != nil {
			return nil, err
		}
		return user, nil
	}

	if !registration.enabled {
		s.logger.WarnContext(ctx, logExternalAuthRegDisabled, logger.FieldEmail, identity.email)
		return nil, ErrRegistrationDisabled
	}

	newUser := &models.User{
		ID:        uuid.New(),
		Email:     identity.email,
		IsActive:  true,
		IsAdmin:   false,
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	if identity.subject != "" {
		newUser.ExternalID = &identity.subject
		newUser.ExternalProviderType = &identity.provider
	}

	if err := s.userStore.Create(ctx, newUser); err != nil {
		s.logger.ErrorContext(ctx, logExternalAuthUserCreateFailed, logger.FieldError, err)
		return nil, err
	}

	s.logger.InfoContext(ctx, logExternalAuthUserCreated, logger.FieldEmail, identity.email, logger.FieldProvider, identity.provider)
	s.sendRegistrationCallback(ctx, registration.callbackURL, newUser, identity.provider)

	return newUser, nil
}

// accountLinkedTo returns the account linked to the identity's provider and
// subject, or the one linked to the subject before providers were recorded,
// whose link it completes.
func (s *ExternalAuthService) accountLinkedTo(ctx context.Context, identity externalIdentity) (*models.User, bool, error) {
	user, err := s.userStore.GetByExternalIdentity(ctx, identity.provider, identity.subject)
	if found, err := s.foundAccount(ctx, user, err); err != nil {
		return nil, false, err
	} else if found {
		return user, true, nil
	}
	legacy, err := s.userStore.GetByUnrecordedExternalLink(ctx, identity.subject)
	found, err := s.foundAccount(ctx, legacy, err)
	if err != nil || !found {
		return nil, false, err
	}
	if err := s.refuseInactive(ctx, legacy); err != nil {
		return nil, true, err
	}
	if err := s.completeUnrecordedLink(ctx, legacy, identity); err != nil {
		return nil, true, err
	}
	return legacy, true, nil
}

// foundAccount reports whether a lookup found an account; a failed lookup is
// returned rather than read as absent, so it never leads to a new account.
func (s *ExternalAuthService) foundAccount(ctx context.Context, user *models.User, err error) (bool, error) {
	if err == nil && user != nil {
		return true, nil
	}
	if err == nil || errors.Is(err, storage.ErrRecordNotFound) {
		return false, nil
	}
	s.logger.ErrorContext(ctx, logExternalAuthLinkFailed, logger.FieldError, err)
	return false, fmt.Errorf("%s: %w", errPrefixFindExternalAccount, err)
}

// completeUnrecordedLink records the provider of a link stored before it was
// recorded. The provider cannot be derived from the stored link, and the same
// subject from another provider is another person, so the provider must also
// assert the account's own email. Such a link may predate the takeover
// guards, so it passes them too. A refusal does not fall back to the email
// lookup, which would create a second account for the same person.
func (s *ExternalAuthService) completeUnrecordedLink(ctx context.Context, user *models.User, identity externalIdentity) error {
	if err := s.refuseTakeover(ctx, user, identity); err != nil {
		return err
	}
	if NormalizeEmail(user.Email) != identity.email {
		return s.refuseLink(ctx, identity, reasonEmailMismatch, ErrExternalIdentityLinkRefused)
	}
	return s.recordLink(ctx, user, identity)
}

// linkExternalIdentity binds an account found by email, unless it is bound to
// another identity or the link would be a takeover.
func (s *ExternalAuthService) linkExternalIdentity(ctx context.Context, user *models.User, identity externalIdentity) error {
	switch {
	case isLinkedTo(user, identity):
		return nil
	case user.ExternalID != nil && *user.ExternalID != "":
		return s.refuseLink(ctx, identity, reasonIdentityConflict, ErrExternalIdentityConflict)
	case identity.subject == "":
		return s.refuseLink(ctx, identity, reasonNoSubject, ErrExternalIdentityLinkRefused)
	}
	if err := s.refuseTakeover(ctx, user, identity); err != nil {
		return err
	}
	return s.recordLink(ctx, user, identity)
}

// refuseTakeover refuses a link a matching email alone would grant: to an
// administrator, from an address the provider did not verify, or to a
// password account whose email nobody confirmed, whose registrant could be
// someone else and would keep signing in with that password.
func (s *ExternalAuthService) refuseTakeover(ctx context.Context, user *models.User, identity externalIdentity) error {
	switch {
	case user.IsAdmin:
		return s.refuseLink(ctx, identity, reasonAdminAccount, ErrExternalIdentityLinkRefused)
	case !identity.emailVerified:
		return s.refuseLink(ctx, identity, reasonEmailNotVerified, ErrEmailNotVerified)
	case !user.EmailVerified && user.PasswordHash != nil:
		return s.refuseLink(ctx, identity, reasonLocalUnconfirmed, ErrExternalIdentityLinkRefused)
	}
	return nil
}

// recordLink writes only the identity columns of an active account, so an
// account deactivated since it was read is refused instead of reactivated.
func (s *ExternalAuthService) recordLink(ctx context.Context, user *models.User, identity externalIdentity) error {
	err := s.userStore.LinkExternalIdentity(ctx, user.ID, identity.provider, identity.subject)
	if errors.Is(err, storage.ErrUserInactive) {
		s.logger.WarnContext(ctx, logExternalAuthUserInactive, logger.FieldUserIDSnake, user.ID)
		return ErrUserNotActive
	}
	if errors.Is(err, storage.ErrExternalLinkRefused) {
		return s.refuseLink(ctx, identity, reasonChangedSinceRead, ErrExternalIdentityLinkRefused)
	}
	if err != nil {
		s.logger.ErrorContext(ctx, logExternalAuthLinkFailed, logger.FieldError, err)
		return fmt.Errorf("%s: %w", errPrefixLinkExternalIdentity, err)
	}
	user.ExternalID = &identity.subject
	user.ExternalProviderType = &identity.provider
	return nil
}

func isLinkedTo(user *models.User, identity externalIdentity) bool {
	return identity.subject != "" && user.ExternalID != nil && *user.ExternalID == identity.subject &&
		user.ExternalProviderType != nil && *user.ExternalProviderType == identity.provider
}

func (s *ExternalAuthService) refuseLink(ctx context.Context, identity externalIdentity, reason string, refusal error) error {
	s.logger.WarnContext(ctx, logExternalAuthLinkRefused, logger.FieldEmail, identity.email, logger.FieldProvider, identity.provider, logger.FieldReason, reason)
	return refusal
}

// issueLocalTokensWithOrg issues local tokens for the user with optional resolved org.
func (s *ExternalAuthService) issueLocalTokensWithOrg(ctx context.Context, user *models.User, resolvedOrgID uuid.UUID) (*grpcservices.AuthLoginResult, error) {
	if err := s.refuseInactive(ctx, user); err != nil {
		return nil, err
	}
	memberships, err := s.membershipStore.ListUserMemberships(ctx, user.ID)
	if err != nil {
		return nil, err
	}

	if len(memberships) == 0 && s.ceProvider != nil {
		ceMembership, ceErr := s.ceProvider.SynthesizeMembership(ctx, user)
		if ceErr != nil {
			return nil, ceErr
		}
		memberships = append(memberships, &models.OrganizationMembershipWithOrg{
			OrgID:              ceMembership.OrgID,
			OrgName:            ceMembership.OrgName,
			Role:               ceMembership.Role,
			IsOrgAdmin:         ceMembership.IsOrgAdmin,
			IsBaseStationAdmin: ceMembership.IsBaseStationAdmin,
			IsEndpointAdmin:    ceMembership.IsEndpointAdmin,
		})
	} else if len(memberships) == 0 {
		s.logger.WarnContext(ctx, logExternalAuthNoMemberships, logger.FieldUserIDSnake, user.ID)
		return nil, ErrMembershipRequired
	}

	// Determine default org
	var defaultOrgID uuid.UUID
	if resolvedOrgID != uuid.Nil {
		for _, m := range memberships {
			if m.OrgID == resolvedOrgID {
				defaultOrgID = resolvedOrgID
				break
			}
		}
		if defaultOrgID == uuid.Nil {
			s.logger.WarnContext(ctx, logExternalAuthOrgNotInMemberships,
				logger.FieldUserIDSnake, user.ID, logger.FieldResolvedOrgID, resolvedOrgID.String())
			defaultOrgID = memberships[0].OrgID
		}
	} else {
		defaultOrgID = memberships[0].OrgID
	}

	accessToken, err := s.tokenIssuer.IssueAccessToken(user.ID, &defaultOrgID)
	if err != nil {
		return nil, err
	}

	profile := newLoginProfile(user, memberships, defaultOrgID)

	s.logger.InfoContext(ctx, logExternalAuthSuccess, logger.FieldUserIDSnake, user.ID)

	return &grpcservices.AuthLoginResult{
		Tokens: &grpcservices.AuthTokens{
			AccessToken:     accessToken,
			AccessExpiresIn: s.tokenIssuer.GetAccessTTL(),
		},
		Profile: profile,
	}, nil
}

// sendRegistrationCallback sends notification to callback URL when user is created.
func (s *ExternalAuthService) sendRegistrationCallback(ctx context.Context, callbackURL string, user *models.User, provider string) {
	if callbackURL == "" {
		return
	}

	payload := registrationCallbackPayload{
		UserID:    user.ID.String(),
		Email:     user.Email,
		Provider:  provider,
		CreatedAt: user.CreatedAt,
	}

	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		s.logger.WarnContext(ctx, logRegistrationCallbackFailed, logger.FieldError, err, logger.FieldStage, callbackStageMarshal)
		return
	}

	status, err := s.callbackClient.Post(ctx, callbackURL, payloadJSON)
	if err != nil {
		s.logger.WarnContext(ctx, logRegistrationCallbackFailed, logger.FieldError, err, logger.FieldStage, callbackStageRequestSend)
		return
	}

	if status >= callbackStatusSuccessMin && status < callbackStatusSuccessMax {
		s.logger.InfoContext(ctx, logRegistrationCallbackSuccess, logger.FieldUserIDSnake, user.ID, logger.FieldStatus, status)
	} else {
		s.logger.WarnContext(ctx, logRegistrationCallbackFailed, logger.FieldStatus, status, logger.FieldUserIDSnake, user.ID)
	}
}

// generateSecureToken generates a cryptographically secure random token from
// the injected entropy source. A read failure is returned to the caller; a
// predictable token must never be issued.
func (s *ExternalAuthService) generateSecureToken(length int) (string, error) {
	bytes := make([]byte, length)
	if _, err := io.ReadFull(s.entropy, bytes); err != nil {
		return "", fmt.Errorf("%w: %w", ErrEntropyUnavailable, err)
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}
