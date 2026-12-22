package resilience

import (
	"net"
	"testing"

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

func TestNewForwardedClientResolver_RefusesANonCIDREdgeEntry(t *testing.T) {
	_, err := NewForwardedClientResolver(ProxyNetworks{Edge: []string{testEdgeIP}})

	assert.ErrorContains(t, err, settingEdgeProxies)
}

const (
	testEdgeCIDR       = "104.16.0.0/13"
	testEdgeIP         = "104.16.0.1"
	testWorkerEdgeCIDR = "2a06:98c0::/29"
	testWorkerEgressIP = "2a06:98c0::1"
	testChosenClientIP = "6.6.6.6"
	testVisitorIP      = "198.51.100.9"
)

func edgeResolver(t *testing.T) *ForwardedClientResolver {
	t.Helper()
	clients, err := NewForwardedClientResolver(ProxyNetworks{
		Trusted: []string{testTrustedProxyCIDR},
		Edge:    []string{testEdgeCIDR, testWorkerEdgeCIDR},
	})
	require.NoError(t, err)
	return clients
}

func TestClientAddress_BehindAnEdge(t *testing.T) {
	cases := []struct {
		name string
		hops string
		want string
	}{
		{name: "browser through the edge", hops: testVisitorIP + ", " + testEdgeIP, want: testVisitorIP},
		{name: "browser that sent its own header", hops: testChosenClientIP + ", " + testVisitorIP + ", " + testEdgeIP, want: testVisitorIP},
		{name: "a Worker cannot choose its client", hops: testChosenClientIP + ", " + testWorkerEgressIP + ", " + testEdgeIP, want: clientaddr.Key(net.ParseIP(testWorkerEgressIP))},
		{name: "direct to the origin", hops: testChosenClientIP + ", " + testVisitorIP, want: testVisitorIP},
		{name: "edge with nothing before it", hops: testEdgeIP, want: testEdgeIP},
		{name: "edge after a malformed hop", hops: "not-an-ip, " + testEdgeIP, want: testEdgeIP},
		{name: "our own proxies after the edge", hops: testVisitorIP + ", " + testEdgeIP + ", 10.10.0.7", want: testVisitorIP},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := edgeResolver(t).ClientAddress(withForwardedFor(newPeerContext(testTrustedProxyIP), tc.hops))

			assert.Equal(t, tc.want, got)
		})
	}
}
