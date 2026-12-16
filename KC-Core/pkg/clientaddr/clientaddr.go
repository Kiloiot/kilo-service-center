// Package clientaddr names the client that per-client limits are kept under.
package clientaddr

import "net"

// Unknown is the client key of a request whose peer address is absent or unparsable.
const Unknown = "unknown"

const (
	ipv6Bits = 128

	// ipv6ClientPrefixBits is the smallest prefix one subscriber is routinely assigned, so its
	// addresses are free to rotate through and count as one client.
	ipv6ClientPrefixBits = 64
)

var ipv6ClientMask = net.CIDRMask(ipv6ClientPrefixBits, ipv6Bits)

// Key returns the client key of ip: the address itself for IPv4, its /64 network for IPv6.
func Key(ip net.IP) string {
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	network := net.IPNet{IP: ip.Mask(ipv6ClientMask), Mask: ipv6ClientMask}
	return network.String()
}

// OfPeer returns the client key of a connection's peer address.
func OfPeer(addr net.Addr) string {
	if addr == nil {
		return Unknown
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		host = addr.String()
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return Unknown
	}
	return Key(ip)
}
