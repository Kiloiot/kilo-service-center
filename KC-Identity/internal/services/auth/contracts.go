// Package auth provides authentication and user management services.
package auth

import (
	"context"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/org"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-Identity/internal/services/grpcservices"
	"github.com/google/uuid"
	"github.com/lestrrat-go/jwx/v3/jwt"
)

// UserStore provides user persistence operations.
type UserStore interface {
	GetByID(ctx context.Context, id uuid.UUID) (*models.User, error)
	GetByEmail(ctx context.Context, email string) (*models.User, error)
	SetPasswordHash(ctx context.Context, userID uuid.UUID, passwordHash string) error
}

// OrganizationMembershipStore provides membership queries.
type OrganizationMembershipStore interface {
	ListUserMemberships(ctx context.Context, userID uuid.UUID) ([]*models.OrganizationMembershipWithOrg, error)
}

// OrgDirectory resolves an organization by its tenant id.
type OrgDirectory interface {
	GetOrgByTenantID(ctx context.Context, tenantID int64) (*models.Organization, error)
}

// RefreshTokenStore provides refresh token persistence.
type RefreshTokenStore interface {
	CreateForPassword(ctx context.Context, token *models.RefreshToken, passwordHash string) error
	GetByHash(ctx context.Context, tokenHash string) (*models.RefreshToken, error)
	Rotate(ctx context.Context, oldTokenID uuid.UUID, newToken *models.RefreshToken) error
	RevokeByUserID(ctx context.Context, userID uuid.UUID) error
}

// LoginAttemptStore counts sign-in attempts per account, per client and for
// the account as a whole, within a window that starts at the first attempt,
// and remembers the clients that signed in to the account.
type LoginAttemptStore interface {
	// ReserveAttempt counts one attempt of client on account and reports whether it was within limits, atomically.
	ReserveAttempt(ctx context.Context, account, client string, limits LoginLimits) (bool, error)
	// ReleaseAttempt uncounts a reserved attempt that did not check a password.
	ReleaseAttempt(ctx context.Context, account, client string) error
	// RecordSuccess forgets client's attempts on account, uncounts the reserved attempt and remembers client as known.
	RecordSuccess(ctx context.Context, account, client string) error
	// ResetAccount forgets every attempt and every known client of account.
	ResetAccount(ctx context.Context, account string) error
}

// LoginLimits bounds the attempts on one account within the window.
type LoginLimits struct {
	// PerClient is the attempts one client may make on the account.
	PerClient int
	// PerAccount is the attempts all clients together may make before only known clients may try.
	PerAccount int
}

// LoginLockout refuses local sign-in to an account from a client past its
// own limit, and from a client the account does not know once the account
// as a whole reached its limit; a known client still signs in.
type LoginLockout struct {
	Attempts LoginAttemptStore
	Limits   LoginLimits
}

// External auth interfaces and types.

// ExternalUserStore extends UserStore with the accounts linked to OIDC/OAuth2 identities.
type ExternalUserStore interface {
	UserStore
	GetByExternalIdentity(ctx context.Context, provider, subject string) (*models.User, error)
	GetByUnrecordedExternalLink(ctx context.Context, subject string) (*models.User, error)
	Create(ctx context.Context, user *models.User) error
	// LinkExternalIdentity records the provider and subject of an active user
	// only; it fails with storage.ErrUserInactive when the user is missing or
	// deactivated.
	LinkExternalIdentity(ctx context.Context, userID uuid.UUID, provider, subject string) error
}

// StateStore provides state/nonce/verifier storage for external auth flows.
// Implementation backed by Redis with TTL expiration.
// Renamed from AuthStateStore to avoid stuttering (auth.StateStore vs auth.AuthStateStore).
type StateStore interface {
	// StoreState stores a state token with associated data and TTL.
	StoreState(ctx context.Context, key string, value []byte, ttl time.Duration) error

	// GetState retrieves and deletes state (atomic get-and-delete for replay prevention).
	GetState(ctx context.Context, key string) ([]byte, error)

	// DeleteState explicitly removes a state token (optional cleanup).
	DeleteState(ctx context.Context, key string) error
}

// State represents stored state data for external auth flows.
// Renamed from AuthState to avoid stuttering (auth.State vs auth.AuthState).
type State struct {
	Provider     string `json:"provider"`                // "oidc" or "oauth2"
	CreatedAt    int64  `json:"created_at"`              // Unix timestamp
	Nonce        string `json:"nonce,omitempty"`         // OIDC nonce parameter
	CodeVerifier string `json:"code_verifier,omitempty"` // PKCE code_verifier
}

// OIDCClient provides OIDC protocol operations.
type OIDCClient interface {
	// GetAuthorizationURL builds the OIDC authorization URL with state and nonce.
	GetAuthorizationURL(state, nonce string) string

	// ExchangeCode exchanges authorization code for tokens.
	ExchangeCode(ctx context.Context, code string) (*OIDCTokenResponse, error)

	// ValidateIDToken validates the ID token and extracts claims.
	// Returns typed claims AND raw claim map for custom claim extraction.
	ValidateIDToken(ctx context.Context, idToken, expectedNonce string) (claims *OIDCClaims, rawClaims map[string]any, err error)
}

// OIDCTokenResponse contains tokens returned from OIDC token endpoint.
type OIDCTokenResponse struct {
	IDToken      string `json:"id_token"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
}

// OIDCClaims contains standard OIDC ID token claims.
type OIDCClaims struct {
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name,omitempty"`
	Nonce         string `json:"nonce,omitempty"`
	Issuer        string `json:"iss"`
	Audience      string `json:"aud"`
	ExpiresAt     int64  `json:"exp"`
	IssuedAt      int64  `json:"iat"`
}

// OAuth2Client provides OAuth2 PKCE protocol operations.
type OAuth2Client interface {
	// GetAuthorizationURL builds the OAuth2 authorization URL with state and
	// PKCE. It fails when the PKCE verifier cannot be generated from secure
	// randomness; no URL is produced from a predictable verifier.
	GetAuthorizationURL(state string) (authURL string, codeVerifier string, err error)

	// ExchangeCode exchanges authorization code for tokens using PKCE verifier.
	ExchangeCode(ctx context.Context, code, codeVerifier string) (*OAuth2TokenResponse, error)

	// GetUserInfo retrieves user info from the userinfo endpoint.
	GetUserInfo(ctx context.Context, accessToken string) (*OAuth2UserInfo, error)
}

// OAuth2TokenResponse contains tokens returned from OAuth2 token endpoint.
type OAuth2TokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
}

// OAuth2UserInfo contains user information from OAuth2 userinfo endpoint.
type OAuth2UserInfo struct {
	ID            string `json:"id,omitempty"`
	Sub           string `json:"sub,omitempty"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name,omitempty"`
}

// OrganizationResolver resolves external org claims to local organization IDs.
// Delegated to KC-Core/pkg/org for cross-service use.
type OrganizationResolver = org.OrganizationResolver

// TokenIssuer is the token capability the local-login service consumes:
// issuing both token kinds, parsing refresh tokens on renewal, and reporting
// their lifetimes.
type TokenIssuer interface {
	IssueAccessToken(userID uuid.UUID, orgID *uuid.UUID) (string, error)
	IssueRefreshToken(userID uuid.UUID) (string, error)
	ParseRefreshToken(tokenString string) (uuid.UUID, jwt.Token, error)
	GetAccessTTL() int64
	GetRefreshTTL() int64
	GetRefreshExpiresAt() time.Time
}

// AccessTokenIssuer is the token capability the external (OIDC/OAuth2) auth
// service consumes: access tokens only, refresh lifecycle handled upstream.
type AccessTokenIssuer interface {
	IssueAccessToken(userID uuid.UUID, orgID *uuid.UUID) (string, error)
	GetAccessTTL() int64
}

// MembershipSynthesizer produces a fallback organization membership for users
// without one, as Community Edition does with its default organization.
type MembershipSynthesizer interface {
	SynthesizeMembership(ctx context.Context, user *models.User) (*grpcservices.OrganizationMembership, error)
}
