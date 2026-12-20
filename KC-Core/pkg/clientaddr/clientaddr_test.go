package clientaddr

import (
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
)

const (
	testPort   = 5000
	testSocket = "/run/kc.sock"
)

func TestKey_IPv4IsTheAddressItself(t *testing.T) {
	assert.Equal(t, "198.51.100.7", Key(net.ParseIP("198.51.100.7")))
	assert.Equal(t, "198.51.100.7", Key(net.ParseIP("::ffff:198.51.100.7")), "an IPv4-mapped address is the IPv4 client")
}

func TestKey_IPv6AddressesOfOne64AreOneClient(t *testing.T) {
	assert.Equal(t, "2001:db8:1:2::/64", Key(net.ParseIP("2001:db8:1:2::1")))
	assert.Equal(t, Key(net.ParseIP("2001:db8:1:2::1")), Key(net.ParseIP("2001:db8:1:2:ffff:ffff:ffff:ffff")))
	assert.NotEqual(t, Key(net.ParseIP("2001:db8:1:2::1")), Key(net.ParseIP("2001:db8:1:3::1")))
}

func TestOfPeer_KeysTheConnectionsAddress(t *testing.T) {
	assert.Equal(t, "192.0.2.1", OfPeer(&net.TCPAddr{IP: net.ParseIP("192.0.2.1"), Port: testPort}))
	assert.Equal(t, "2001:db8::/64", OfPeer(&net.TCPAddr{IP: net.ParseIP("2001:db8::5"), Port: testPort}))
	assert.Equal(t, Unknown, OfPeer(nil))
	assert.Equal(t, Unknown, OfPeer(&net.UnixAddr{Name: testSocket, Net: "unix"}))
}
