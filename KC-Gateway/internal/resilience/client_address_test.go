package resilience

import (
	"context"
	"net"
	"testing"

	grpcconst "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"google.golang.org/grpc/metadata"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/clientaddr"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

func TestClientAddress_IsThePeerWithoutTrustedProxies(t *testing.T) {
	clients, err := NewForwardedClientResolver(ProxyNetworks{})
	require.NoError(t, err)

	got := clients.ClientAddress(withForwardedFor(newPeerContext("203.0.113.7"), "198.51.100.1"))

	assert.Equal(t, "203.0.113.7", got)
}

func TestClientAddress_IsTheNearestUntrustedHopBehindATrustedProxy(t *testing.T) {
	clients, err := NewForwardedClientResolver(ProxyNetworks{Trusted: []string{testTrustedProxyCIDR}})
	require.NoError(t, err)

	got := clients.ClientAddress(withForwardedFor(newPeerContext(testTrustedProxyIP), "1.2.3.4, 198.51.100.9, 10.10.0.7"))

	assert.Equal(t, "198.51.100.9", got, "hops left of the first untrusted one are client-controlled")
}

func TestClientAddress_FallsBackToThePeerOnAMalformedHop(t *testing.T) {
	clients, err := NewForwardedClientResolver(ProxyNetworks{Trusted: []string{testTrustedProxyCIDR}})
	require.NoError(t, err)

	got := clients.ClientAddress(withForwardedFor(newPeerContext(testTrustedProxyIP), "198.51.100.9, not-an-ip"))

	assert.Equal(t, testTrustedProxyIP, got)
}

func TestClientAddress_UnknownWithoutAPeer(t *testing.T) {
	clients, err := NewForwardedClientResolver(ProxyNetworks{})
	require.NoError(t, err)

	assert.Equal(t, clientaddr.Unknown, clients.ClientAddress(testutil.TestContext()))
}

func TestNewForwardedClientResolver_RefusesANonCIDREntry(t *testing.T) {
	_, err := NewForwardedClientResolver(ProxyNetworks{Trusted: []string{testTrustedProxyIP}})

	assert.ErrorContains(t, err, testTrustedProxyIP)
}

func TestNewForwardedClientResolver_RefusesANonCIDRCloudflareEntry(t *testing.T) {
	_, err := NewForwardedClientResolver(ProxyNetworks{Cloudflare: []string{testCloudflareIP}})

	assert.ErrorContains(t, err, settingCloudflareProxies)
}

const (
	testCloudflareCIDR       = "104.16.0.0/13"
	testCloudflareIP         = "104.16.0.1"
	testWorkerCloudflareCIDR = "2a06:98c0::/29"
	testWorkerEgressIP       = "2a06:98c0::1"
	testChosenClientIP       = "6.6.6.6"
	testVisitorIP            = "198.51.100.9"
)

func cloudflareResolver(t *testing.T) *ForwardedClientResolver {
	t.Helper()
	clients, err := NewForwardedClientResolver(ProxyNetworks{
		Trusted:    []string{testTrustedProxyCIDR},
		Cloudflare: []string{testCloudflareCIDR, testWorkerCloudflareCIDR},
	})
	require.NoError(t, err)
	return clients
}

func forwarded(hops string, connectingIP ...string) context.Context {
	pairs := []string{grpcconst.MetadataKeyForwardedFor, hops}
	for _, ip := range connectingIP {
		pairs = append(pairs, grpcconst.MetadataKeyCFConnectingIP, ip)
	}
	return metadata.NewIncomingContext(newPeerContext(testTrustedProxyIP), metadata.Pairs(pairs...))
}

func TestClientAddress_BehindCloudflare(t *testing.T) {
	cases := []struct {
		name string
		ctx  context.Context
		want string
	}{
		{name: "browser through Cloudflare", ctx: forwarded(testVisitorIP+", "+testCloudflareIP, testVisitorIP), want: testVisitorIP},
		{name: "a forwarded-for chosen before Cloudflare is ignored", ctx: forwarded(testChosenClientIP+", "+testCloudflareIP, testVisitorIP), want: testVisitorIP},
		{name: "a Worker counts under its own address", ctx: forwarded(testChosenClientIP+", "+testWorkerEgressIP+", "+testCloudflareIP, testWorkerEgressIP), want: clientaddr.Key(net.ParseIP(testWorkerEgressIP))},
		{name: "a connecting address sent straight to the origin is ignored", ctx: forwarded(testVisitorIP, testChosenClientIP), want: testVisitorIP},
		{name: "a Cloudflare address claimed straight to the origin is ignored", ctx: forwarded(testCloudflareIP+", "+testVisitorIP, testChosenClientIP), want: testVisitorIP},
		{name: "Cloudflare without a connecting address counts under Cloudflare", ctx: forwarded(testVisitorIP + ", " + testCloudflareIP), want: testCloudflareIP},
		{name: "a malformed connecting address counts under Cloudflare", ctx: forwarded(testCloudflareIP, "not-an-ip"), want: testCloudflareIP},
		{name: "two connecting addresses count under Cloudflare", ctx: forwarded(testCloudflareIP, testVisitorIP, testChosenClientIP), want: testCloudflareIP},
		{name: "our own proxies after Cloudflare", ctx: forwarded(testCloudflareIP+", 10.10.0.7", testVisitorIP), want: testVisitorIP},
		{name: "IPv4-mapped Cloudflare hop", ctx: forwarded("::ffff:"+testCloudflareIP, testVisitorIP), want: testVisitorIP},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, cloudflareResolver(t).ClientAddress(tc.ctx))
		})
	}
}

func TestClientAddress_ReadsEveryForwardedForValue(t *testing.T) {
	clients, err := NewForwardedClientResolver(ProxyNetworks{Trusted: []string{testTrustedProxyCIDR}})
	require.NoError(t, err)
	ctx := metadata.NewIncomingContext(newPeerContext(testTrustedProxyIP), metadata.Pairs(
		grpcconst.MetadataKeyForwardedFor, testChosenClientIP,
		grpcconst.MetadataKeyForwardedFor, testVisitorIP+", 10.10.0.7",
	))

	assert.Equal(t, testVisitorIP, clients.ClientAddress(ctx))
}
