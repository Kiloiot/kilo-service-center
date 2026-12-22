package resilience

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/config"
	grpcconst "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-Gateway/internal/rpccatalog"
)

type mockServerStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (m *mockServerStream) Context() context.Context {
	return m.ctx
}

// Test rate-limit policy values and fixtures.
const (
	testPeerPort            = 12345
	testRateLimitEnabled    = true
	testBurst               = 3
	testCleanupInterval     = 5 * time.Minute
	testSingleRequestPerMin = 1
	testSingleBurst         = 1
	testTrustedProxyCIDR    = "10.10.0.0/16"
	testTrustedProxyIP      = "10.10.0.5"
	testMaxClients          = 4
	testDefaultMaxClients   = 1000
)

func newPeerContext(ip string) context.Context {
	return peer.NewContext(testutil.TestContext(), &peer.Peer{
		Addr: &net.TCPAddr{IP: net.ParseIP(ip), Port: testPeerPort},
	})
}

func withOrganization(ctx context.Context, orgID string) context.Context {
	return metadata.NewIncomingContext(ctx, metadata.Pairs(grpcconst.MetadataKeyOrganizationID, orgID))
}

func withForwardedFor(ctx context.Context, hops string) context.Context {
	return metadata.NewIncomingContext(ctx, metadata.Pairs(grpcconst.MetadataKeyForwardedFor, hops))
}

// slowConfig gives every class the burst and a refill too slow to matter during a test.
func slowConfig(burst int) config.GatewayRateLimitConfig {
	budget := config.GatewayRateLimitClass{RequestsPerMin: testSingleRequestPerMin, Burst: burst}
	return config.GatewayRateLimitConfig{
		Enabled:         testRateLimitEnabled,
		CleanupInterval: testCleanupInterval,
		MaxClients:      testDefaultMaxClients,
		Classes: map[string]config.GatewayRateLimitClass{
			config.RateLimitClassRegistration: budget,
			config.RateLimitClassCredential:   budget,
			config.RateLimitClassRefresh:      budget,
			config.RateLimitClassCertificate:  budget,
		},
	}
}

func newLimiter(t *testing.T, cfg config.GatewayRateLimitConfig, trusted ...string) *MethodRateLimiter {
	t.Helper()
	clients, err := NewForwardedClientResolver(ProxyNetworks{Trusted: trusted})
	require.NoError(t, err)
	rl, err := NewMethodRateLimiter(cfg, rpccatalog.RateLimitClasses(), rpccatalog.OrganizationScopedRateLimitClasses(), clients)
	require.NoError(t, err)
	t.Cleanup(rl.Close)
	return rl
}

func passHandler(_ interface{}, _ grpc.ServerStream) error {
	return nil
}

func call(ctx context.Context, rl *MethodRateLimiter, method string) error {
	return rl.StreamInterceptor()(nil, &mockServerStream{ctx: ctx}, &grpc.StreamServerInfo{FullMethod: method}, passHandler)
}

// exhaust spends the burst of one client and returns the error of the next call.
func exhaust(ctx context.Context, t *testing.T, rl *MethodRateLimiter, method string, burst int) error {
	t.Helper()
	for i := 0; i < burst; i++ {
		require.NoError(t, call(ctx, rl, method), "request %d within burst", i+1)
	}
	return call(ctx, rl, method)
}

func TestRateLimiter_AllowsNonLimitedMethods(t *testing.T) {
	rl := newLimiter(t, slowConfig(testSingleBurst))
	ctx := newPeerContext("192.168.1.1")

	for i := 0; i < testBurst; i++ {
		require.NoError(t, call(ctx, rl, pb.KiloCenterService_ListEndPoints_FullMethodName))
	}
}

func TestRateLimiter_LoginFromOneAddressIsExhausted(t *testing.T) {
	rl := newLimiter(t, slowConfig(testBurst))

	err := exhaust(newPeerContext("10.0.0.9"), t, rl, pb.IdentityService_Login_FullMethodName, testBurst)

	require.Equal(t, codes.ResourceExhausted, status.Code(err))
}

func TestRateLimiter_EveryCredentialRPCIsLimited(t *testing.T) {
	for _, method := range []string{
		pb.KiloCenterService_Login_FullMethodName,
		pb.IdentityService_RefreshTokens_FullMethodName,
		pb.IdentityService_ChangePassword_FullMethodName,
		pb.KiloCenterService_ExchangeOIDC_FullMethodName,
		pb.IdentityService_ExchangeOAuth2_FullMethodName,
		pb.CoreService_CompleteCEOnboarding_FullMethodName,
		pb.KiloCenterService_RegisterAccount_FullMethodName,
	} {
		t.Run(method, func(t *testing.T) {
			rl := newLimiter(t, slowConfig(testSingleBurst))
			err := exhaust(newPeerContext("10.0.0.1"), t, rl, method, testSingleBurst)
			assert.Equal(t, codes.ResourceExhausted, status.Code(err))
		})
	}
}

// One client signs at most the default certificate burst of new base station
// certificates at once, through either service; listing stays unlimited.
func TestRateLimiter_CertificateIssuanceIsLimitedAtTheDefaults(t *testing.T) {
	defaults, err := config.LoadGateway("")
	require.NoError(t, err)
	rl := newLimiter(t, defaults.Gateway.RateLimit)
	ctx := newPeerContext("10.0.0.7")

	for i := 0; i < config.DefaultGatewayRateLimitCertificateBurst; i++ {
		method := pb.KiloCenterService_GenerateCertificate_FullMethodName
		if i%2 == 1 {
			method = pb.CoreService_GenerateCertificate_FullMethodName
		}
		require.NoError(t, call(ctx, rl, method), "certificate %d within burst", i+1)
	}
	err = call(ctx, rl, pb.CoreService_GenerateCertificate_FullMethodName)
	assert.Equal(t, codes.ResourceExhausted, status.Code(err))
	assert.NoError(t, call(ctx, rl, pb.KiloCenterService_DownloadBaseStationCertificate_FullMethodName))
	assert.NoError(t, call(newPeerContext("10.0.0.8"), rl, pb.KiloCenterService_GenerateCertificate_FullMethodName),
		"another client keeps its own budget")
}

func TestRateLimiter_MethodsOfOneClassShareTheBudget(t *testing.T) {
	rl := newLimiter(t, slowConfig(testSingleBurst))
	ctx := newPeerContext("10.0.0.2")

	require.NoError(t, call(ctx, rl, pb.IdentityService_RegisterAccount_FullMethodName))

	err := call(ctx, rl, pb.KiloCenterService_RegisterAccount_FullMethodName)
	assert.Equal(t, codes.ResourceExhausted, status.Code(err))
}

func TestRateLimiter_ClassesKeepSeparateBudgets(t *testing.T) {
	rl := newLimiter(t, slowConfig(testSingleBurst))
	ctx := newPeerContext("10.0.0.3")

	require.NoError(t, call(ctx, rl, pb.IdentityService_RegisterAccount_FullMethodName))

	assert.NoError(t, call(ctx, rl, pb.IdentityService_Login_FullMethodName),
		"spending the registration budget must not spend the credential budget")
}

func TestRateLimiter_PasswordGuessesDoNotSpendTheRefreshBudget(t *testing.T) {
	rl := newLimiter(t, slowConfig(testSingleBurst))
	ctx := newPeerContext("10.0.0.4")

	err := exhaust(ctx, t, rl, pb.IdentityService_Login_FullMethodName, testSingleBurst)
	require.Equal(t, codes.ResourceExhausted, status.Code(err))

	assert.NoError(t, call(ctx, rl, pb.IdentityService_RefreshTokens_FullMethodName),
		"signed-in sessions must keep refreshing while their address is guessing passwords")
}

func TestRateLimiter_DifferentIPsIndependent(t *testing.T) {
	rl := newLimiter(t, slowConfig(testSingleBurst))

	err := exhaust(newPeerContext("172.16.0.1"), t, rl, pb.IdentityService_Login_FullMethodName, testSingleBurst)
	require.Error(t, err)

	assert.NoError(t, call(newPeerContext("172.16.0.2"), rl, pb.IdentityService_Login_FullMethodName))
}

func TestRateLimiter_ForwardedForFromAnUntrustedPeerIsIgnored(t *testing.T) {
	rl := newLimiter(t, slowConfig(testSingleBurst))
	attacker := newPeerContext("203.0.113.7")

	require.NoError(t, call(withForwardedFor(attacker, "198.51.100.1"), rl, pb.IdentityService_Login_FullMethodName))

	err := call(withForwardedFor(attacker, "198.51.100.2"), rl, pb.IdentityService_Login_FullMethodName)
	assert.Equal(t, codes.ResourceExhausted, status.Code(err), "a spoofed header must not buy a fresh budget")
}

func TestRateLimiter_ClientsBehindATrustedProxyKeepSeparateBudgets(t *testing.T) {
	rl := newLimiter(t, slowConfig(testSingleBurst), testTrustedProxyCIDR)
	proxy := newPeerContext(testTrustedProxyIP)

	err := exhaust(withForwardedFor(proxy, "198.51.100.1"), t, rl, pb.IdentityService_Login_FullMethodName, testSingleBurst)
	require.Equal(t, codes.ResourceExhausted, status.Code(err))

	assert.NoError(t, call(withForwardedFor(proxy, "198.51.100.2"), rl, pb.IdentityService_Login_FullMethodName))
}

func TestRateLimiter_MissingClassBudgetIsAConfigurationError(t *testing.T) {
	cfg := slowConfig(testSingleBurst)
	delete(cfg.Classes, config.RateLimitClassCredential)
	clients, err := NewForwardedClientResolver(ProxyNetworks{})
	require.NoError(t, err)

	_, err = NewMethodRateLimiter(cfg, rpccatalog.RateLimitClasses(), nil, clients)

	assert.ErrorContains(t, err, config.RateLimitClassCredential)
}

func TestRateLimiter_DoubleClose(t *testing.T) {
	rl := newLimiter(t, slowConfig(testSingleBurst))

	assert.NotPanics(t, func() {
		rl.Close()
		rl.Close()
	})
}

func TestRateLimiter_IPv6ClientsShareTheBudgetOfTheir64Prefix(t *testing.T) {
	rl := newLimiter(t, slowConfig(testSingleBurst))

	require.NoError(t, call(newPeerContext("2001:db8:1:2::1"), rl, pb.IdentityService_Login_FullMethodName))

	err := call(newPeerContext("2001:db8:1:2:ffff::7"), rl, pb.IdentityService_Login_FullMethodName)
	assert.Equal(t, codes.ResourceExhausted, status.Code(err), "rotating addresses inside one /64 must not buy a fresh budget")
	assert.NoError(t, call(newPeerContext("2001:db8:1:3::1"), rl, pb.IdentityService_Login_FullMethodName),
		"another /64 is another client")
}

func TestRateLimiter_KeepsAtMostMaxClientsBucketsAndEvictsTheOldest(t *testing.T) {
	cfg := slowConfig(testSingleBurst)
	cfg.MaxClients = testMaxClients
	rl := newLimiter(t, cfg)

	for i := 0; i <= testMaxClients; i++ {
		require.NoError(t, call(newPeerContext(net.IPv4(198, 51, 100, byte(i+1)).String()), rl, pb.IdentityService_Login_FullMethodName))
	}

	assert.Equal(t, testMaxClients, rl.buckets[config.RateLimitClassCredential].len())
	assert.NoError(t, call(newPeerContext("198.51.100.1"), rl, pb.IdentityService_Login_FullMethodName),
		"the oldest bucket made room for the newest")
	err := call(newPeerContext(net.IPv4(198, 51, 100, byte(testMaxClients+1)).String()), rl, pb.IdentityService_Login_FullMethodName)
	assert.Equal(t, codes.ResourceExhausted, status.Code(err), "the newest bucket is kept")
}

func TestRateLimiter_OrganizationsBehindOneServiceKeepSeparateCertificateBudgets(t *testing.T) {
	rl := newLimiter(t, slowConfig(testBurst))
	platform := newPeerContext("10.128.170.4")
	first := withOrganization(platform, "6f1c2a0e-1111-4c3d-9a1b-000000000001")
	second := withOrganization(platform, "6f1c2a0e-1111-4c3d-9a1b-000000000002")

	err := exhaust(first, t, rl, pb.CoreService_GenerateCertificate_FullMethodName, testBurst)
	require.Equal(t, codes.ResourceExhausted, status.Code(err))

	require.NoError(t, call(second, rl, pb.CoreService_GenerateCertificate_FullMethodName),
		"one organization spending its certificate budget must not block another behind the same service")
}

func TestRateLimiter_NamingAnotherOrganizationDoesNotRefreshTheLoginBudget(t *testing.T) {
	rl := newLimiter(t, slowConfig(testBurst))
	client := newPeerContext("10.0.0.9")

	err := exhaust(withOrganization(client, "6f1c2a0e-1111-4c3d-9a1b-000000000001"), t, rl,
		pb.IdentityService_Login_FullMethodName, testBurst)
	require.Equal(t, codes.ResourceExhausted, status.Code(err))

	err = call(withOrganization(client, "6f1c2a0e-1111-4c3d-9a1b-000000000002"), rl, pb.IdentityService_Login_FullMethodName)
	assert.Equal(t, codes.ResourceExhausted, status.Code(err), "sign-in budgets are per client only")
}

// A client cycling made-up organizations through the certificate RPC fills
// only the certificate budgets; another client's sign-in budget stays spent.
func TestRateLimiter_AFloodOfOneClassKeepsAnotherClassesBudgets(t *testing.T) {
	cfg := slowConfig(testSingleBurst)
	cfg.MaxClients = testMaxClients
	rl := newLimiter(t, cfg)
	victim := newPeerContext("203.0.113.20")
	require.NoError(t, call(victim, rl, pb.IdentityService_Login_FullMethodName))

	attacker := newPeerContext("198.51.100.66")
	for i := 0; i < 10*testMaxClients; i++ {
		org := withOrganization(attacker, "6f1c2a0e-1111-4c3d-9a1b-"+fmt.Sprintf("%012d", i))
		_ = call(org, rl, pb.CoreService_GenerateCertificate_FullMethodName)
	}

	err := call(victim, rl, pb.IdentityService_Login_FullMethodName)
	assert.Equal(t, codes.ResourceExhausted, status.Code(err), "the sign-in budget was not evicted")
	assert.LessOrEqual(t, rl.buckets[config.RateLimitClassCertificate].len(), testMaxClients)
}

func (b *clientBuckets) len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.order.Len()
}
