package resilience

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/clientaddr"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

func TestClientAddress_IsThePeerWithoutTrustedProxies(t *testing.T) {
	clients, err := NewForwardedClientResolver(nil)
	require.NoError(t, err)

	got := clients.ClientAddress(withForwardedFor(newPeerContext("203.0.113.7"), "198.51.100.1"))

	assert.Equal(t, "203.0.113.7", got)
}

func TestClientAddress_IsTheNearestUntrustedHopBehindATrustedProxy(t *testing.T) {
	clients, err := NewForwardedClientResolver([]string{testTrustedProxyCIDR})
	require.NoError(t, err)

	got := clients.ClientAddress(withForwardedFor(newPeerContext(testTrustedProxyIP), "1.2.3.4, 198.51.100.9, 10.10.0.7"))

	assert.Equal(t, "198.51.100.9", got, "hops left of the first untrusted one are client-controlled")
}

func TestClientAddress_FallsBackToThePeerOnAMalformedHop(t *testing.T) {
	clients, err := NewForwardedClientResolver([]string{testTrustedProxyCIDR})
	require.NoError(t, err)

	got := clients.ClientAddress(withForwardedFor(newPeerContext(testTrustedProxyIP), "198.51.100.9, not-an-ip"))

	assert.Equal(t, testTrustedProxyIP, got)
}

func TestClientAddress_UnknownWithoutAPeer(t *testing.T) {
	clients, err := NewForwardedClientResolver(nil)
	require.NoError(t, err)

	assert.Equal(t, clientaddr.Unknown, clients.ClientAddress(testutil.TestContext()))
}

func TestNewForwardedClientResolver_RefusesANonCIDREntry(t *testing.T) {
	_, err := NewForwardedClientResolver([]string{testTrustedProxyIP})

	assert.ErrorContains(t, err, testTrustedProxyIP)
}
