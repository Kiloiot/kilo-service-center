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

// Settings whose entries must be CIDRs, named in the error of a bad entry.
const (
	settingTrustedProxies = "gateway.rate_limit.trusted_proxies"
	settingEdgeProxies    = "gateway.rate_limit.edge_proxies"
)

// errFmtInvalidProxyCIDR reports a proxy list entry that is not a CIDR.
const errFmtInvalidProxyCIDR = "%s entry %q: %w"

// ProxyNetworks are the CIDRs of the proxies in front of the gateway.
type ProxyNetworks struct {
	// Trusted proxies are ours: every hop they append is believed.
	Trusted []string
	// Edge proxies are a CDN in front of ours: the hop an edge address
	// appended names the client, whatever that client claims before it.
	Edge []string
}

// ForwardedClientResolver names the client a request is accounted to: the
// connection's peer, or, when the peer is a trusted proxy, the client
// X-Forwarded-For names past the trusted and edge proxies.
type ForwardedClientResolver struct {
	trusted []*net.IPNet
	edge    []*net.IPNet
}

// NewForwardedClientResolver trusts the X-Forwarded-For of peers inside the
// trusted CIDRs; with none, every request is accounted to its peer.
func NewForwardedClientResolver(proxies ProxyNetworks) (*ForwardedClientResolver, error) {
	trusted, err := parseNetworks(settingTrustedProxies, proxies.Trusted)
	if err != nil {
		return nil, err
	}
	edge, err := parseNetworks(settingEdgeProxies, proxies.Edge)
	if err != nil {
		return nil, err
	}
	return &ForwardedClientResolver{trusted: trusted, edge: edge}, nil
}

func parseNetworks(setting string, cidrs []string) ([]*net.IPNet, error) {
	networks := make([]*net.IPNet, 0, len(cidrs))
	for _, cidr := range cidrs {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			return nil, fmt.Errorf(errFmtInvalidProxyCIDR, setting, cidr, err)
		}
		networks = append(networks, network)
	}
	return networks, nil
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
	if !contains(r.trusted, peerIP) {
		return clientaddr.Key(peerIP)
	}
	if client := r.forwardedClient(forwardedHops(ctx)); client != nil {
		return clientaddr.Key(client)
	}
	return clientaddr.Key(peerIP)
}

// forwardedClient walks the hops from the right, where our proxies append,
// past the trusted ones. An edge hop was appended by our proxy, so the hop
// left of it is the one the edge itself appended: its client, which may be
// another edge address (a Worker) but never one the client chose. Nil when
// no hop parses.
func (r *ForwardedClientResolver) forwardedClient(hops []string) net.IP {
	for i := len(hops) - 1; i >= 0; i-- {
		hop := parseHop(hops[i])
		if hop == nil {
			return nil
		}
		if contains(r.trusted, hop) {
			continue
		}
		if contains(r.edge, hop) && i > 0 {
			if client := parseHop(hops[i-1]); client != nil {
				return client
			}
		}
		return hop
	}
	return nil
}

func parseHop(hop string) net.IP {
	return net.ParseIP(strings.TrimSpace(hop))
}

func contains(networks []*net.IPNet, ip net.IP) bool {
	for _, network := range networks {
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
