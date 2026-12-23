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
	settingTrustedProxies    = "gateway.rate_limit.trusted_proxies"
	settingCloudflareProxies = "gateway.rate_limit.cloudflare_proxies"
)

// errFmtInvalidProxyCIDR reports a proxy list entry that is not a CIDR.
const errFmtInvalidProxyCIDR = "%s entry %q: %w"

// ProxyNetworks are the CIDRs of the proxies in front of the gateway.
type ProxyNetworks struct {
	// Trusted proxies are ours: every hop they append is believed.
	Trusted []string
	// Cloudflare ranges in front of ours: a request our proxy received from
	// one is counted under the address Cloudflare names in CF-Connecting-IP.
	Cloudflare []string
}

// ForwardedClientResolver names the client a request is accounted to: the
// connection's peer or, when the peer is a trusted proxy, the first hop
// X-Forwarded-For names past the trusted proxies; when that hop is
// Cloudflare, the client Cloudflare names.
type ForwardedClientResolver struct {
	trusted    []*net.IPNet
	cloudflare []*net.IPNet
}

// NewForwardedClientResolver trusts the X-Forwarded-For of peers inside the
// trusted CIDRs; with none, every request is accounted to its peer.
func NewForwardedClientResolver(proxies ProxyNetworks) (*ForwardedClientResolver, error) {
	trusted, err := parseNetworks(settingTrustedProxies, proxies.Trusted)
	if err != nil {
		return nil, err
	}
	cloudflare, err := parseNetworks(settingCloudflareProxies, proxies.Cloudflare)
	if err != nil {
		return nil, err
	}
	return &ForwardedClientResolver{trusted: trusted, cloudflare: cloudflare}, nil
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
	hop := r.forwardedClient(forwardedHops(ctx))
	if hop == nil {
		return clientaddr.Key(peerIP)
	}
	if contains(r.cloudflare, hop) {
		if client := cloudflareClient(ctx); client != nil {
			return clientaddr.Key(client)
		}
	}
	return clientaddr.Key(hop)
}

// forwardedClient walks the hops from the right, where our proxies append,
// and returns the first one they did not append: the address our outermost
// proxy received the request from. Nil when no hop parses.
func (r *ForwardedClientResolver) forwardedClient(hops []string) net.IP {
	for i := len(hops) - 1; i >= 0; i-- {
		hop := parseHop(hops[i])
		if hop == nil || !contains(r.trusted, hop) {
			return hop
		}
	}
	return nil
}

// cloudflareClient reads the address Cloudflare connected from. A client
// cannot set it: Cloudflare overwrites it, and it is read only for a request
// our proxy received from a Cloudflare address.
func cloudflareClient(ctx context.Context) net.IP {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return nil
	}
	values := md.Get(grpcconst.MetadataKeyCFConnectingIP)
	if len(values) != 1 {
		return nil
	}
	return parseHop(values[0])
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
