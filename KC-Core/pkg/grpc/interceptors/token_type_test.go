package interceptors

import (
	"testing"

	"github.com/google/uuid"
	"github.com/lestrrat-go/jwx/v2/jwa"
	"github.com/lestrrat-go/jwx/v2/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/config"
	grpcconst "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

// Claims of locally issued tokens in the token-type and tenant-claim tests.
const (
	tokenTestTenantClaim = "urn:kilocenter:org_id"
	tokenTestTenant      = "3"
	tokenTestFallback    = "org_id"
)

func hmacInterceptor(t *testing.T) *AuthInterceptor {
	t.Helper()
	ai, err := NewAuthInterceptor(AuthConfig{Enabled: testAuthEnabled, HMACSecret: testHMACSecret, TenantClaim: tokenTestTenantClaim})
	require.NoError(t, err)
	return ai
}

func bearer(t *testing.T, claims map[string]any) metadata.MD {
	t.Helper()
	token := jwt.New()
	require.NoError(t, token.Set(jwt.SubjectKey, uuid.NewString()))
	for name, value := range claims {
		require.NoError(t, token.Set(name, value))
	}
	signed, err := jwt.Sign(token, jwt.WithKey(jwa.HS256, []byte(testHMACSecret)))
	require.NoError(t, err)
	return metadata.Pairs(grpcconst.MetadataKeyAuthorization, grpcconst.BearerPrefix+string(signed))
}

func authenticateWith(t *testing.T, md metadata.MD) error {
	t.Helper()
	_, err := hmacInterceptor(t).authenticate(metadata.NewIncomingContext(testutil.TestContext(), md), testNonExemptMethod)
	return err
}

func TestAuthenticateJWT_AcceptsAnAccessToken(t *testing.T) {
	err := authenticateWith(t, bearer(t, map[string]any{
		config.AuthClaimTokenType: config.AuthTokenTypeAccess, tokenTestTenantClaim: tokenTestTenant,
	}))

	require.NoError(t, err)
}

func TestAuthenticateJWT_RefusesARefreshTokenCarryingATenant(t *testing.T) {
	err := authenticateWith(t, bearer(t, map[string]any{
		config.AuthClaimTokenType: config.AuthTokenTypeRefresh, tokenTestTenantClaim: tokenTestTenant,
	}))

	assert.Equal(t, codes.Unauthenticated, status.Code(err))
}

func TestAuthenticateJWT_RefusesALocalTokenWithoutAType(t *testing.T) {
	err := authenticateWith(t, bearer(t, map[string]any{tokenTestTenantClaim: tokenTestTenant}))

	assert.Equal(t, codes.Unauthenticated, status.Code(err))
}

func TestAuthenticateJWT_ReadsOnlyTheConfiguredTenantClaim(t *testing.T) {
	err := authenticateWith(t, bearer(t, map[string]any{
		config.AuthClaimTokenType: config.AuthTokenTypeAccess,
		tokenTestTenantClaim:      map[string]any{tokenTestFallback: tokenTestTenant},
		tokenTestFallback:         tokenTestTenant,
	}))

	assert.Equal(t, codes.Unauthenticated, status.Code(err), "another claim must not stand in for the configured one")
}
