package resilience

import (
	"context"
	"fmt"
	"net"
	"strings"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/clientaddr"
	grpcconst "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

// forwardedForSeparator separates the hops of one X-Forwarded-For value.
const forwardedForSeparator = ","

// errFmtInvalidTrustedProxy reports a trusted_proxies entry that is not a CIDR.
const errFmtInvalidTrustedProxy = "gateway.rate_limit.trusted_proxies entry %q: %w"

// ForwardedClientResolver names the client a request is accounted to: the
// connection's peer, or, when the peer is a trusted proxy, the nearest
// untrusted hop of X-Forwarded-For.
type ForwardedClientResolver struct {
	trusted []*net.IPNet
}

// NewForwardedClientResolver trusts the X-Forwarded-For of peers inside the
// given CIDRs; with none, every request is accounted to its peer.
func NewForwardedClientResolver(trustedProxies []string) (*ForwardedClientResolver, error) {
	trusted := make([]*net.IPNet, 0, len(trustedProxies))
	for _, cidr := range trustedProxies {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			return nil, fmt.Errorf(errFmtInvalidTrustedProxy, cidr, err)
		}
		trusted = append(trusted, network)
	}
	return &ForwardedClientResolver{trusted: trusted}, nil
}

// ClientAddress returns the client key the request's budget is kept under (clientaddr.Key).
func (r *ForwardedClientResolver) ClientAddress(ctx context.Context) string {
	p, ok := peer.FromContext(ctx)
	if !ok || p.Addr == nil {
		return clientaddr.Unknown
	}
	host := hostOf(p.Addr.String())
	peerIP := net.ParseIP(host)
	if peerIP == nil {
		return host
	}
	if !r.isTrusted(peerIP) {
		return clientaddr.Key(peerIP)
	}
	// Hops are appended left to right, so only the right end was written by
	// proxies we trust; the first untrusted hop from the right is the client.
	hops := forwardedHops(ctx)
	for i := len(hops) - 1; i >= 0; i-- {
		hop := net.ParseIP(strings.TrimSpace(hops[i]))
		if hop == nil {
			break
		}
		if !r.isTrusted(hop) {
			return clientaddr.Key(hop)
		}
	}
	return clientaddr.Key(peerIP)
}

func (r *ForwardedClientResolver) isTrusted(ip net.IP) bool {
	for _, network := range r.trusted {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func forwardedHops(ctx context.Context) []string {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return nil
	}
	return strings.Split(strings.Join(md.Get(grpcconst.MetadataKeyForwardedFor), forwardedForSeparator), forwardedForSeparator)
}

// hostOf strips the port from an "ip:port" peer address.
func hostOf(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}
