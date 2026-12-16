package interceptors

import (
	"context"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/clientaddr"
	grpcconst "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

// ClientAddressInterceptor records the client every call is accounted to: the
// address the gateway names, when the caller proves it is the gateway, and
// the connection's peer otherwise. It runs on public methods too, since
// sign-in limits are kept per client.
type ClientAddressInterceptor struct {
	peers PeerAuthenticator
}

// NewClientAddressInterceptor trusts the client-address header only from
// callers presenting secret; empty, allowed only on a loopback address, trusts every caller.
func NewClientAddressInterceptor(secret string) *ClientAddressInterceptor {
	return &ClientAddressInterceptor{peers: NewPeerAuthenticator(secret)}
}

// UnaryInterceptor returns the unary server interceptor.
func (c *ClientAddressInterceptor) UnaryInterceptor() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req interface{}, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (interface{}, error) {
		return handler(c.withClientAddress(ctx), req)
	}
}

// StreamInterceptor returns the stream server interceptor.
func (c *ClientAddressInterceptor) StreamInterceptor() grpc.StreamServerInterceptor {
	return func(srv interface{}, ss grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		return handler(srv, &contextServerStream{ServerStream: ss, ctx: c.withClientAddress(ss.Context())})
	}
}

func (c *ClientAddressInterceptor) withClientAddress(ctx context.Context) context.Context {
	if c.peers.Authenticate(ctx) == nil {
		if md, ok := metadata.FromIncomingContext(ctx); ok {
			if named := md.Get(grpcconst.MetadataKeyInternalClientAddress); len(named) == 1 && named[0] != "" {
				return pkgcontext.WithClientAddress(ctx, named[0])
			}
		}
	}
	p, ok := peer.FromContext(ctx)
	if !ok {
		return pkgcontext.WithClientAddress(ctx, clientaddr.Unknown)
	}
	return pkgcontext.WithClientAddress(ctx, clientaddr.OfPeer(p.Addr))
}
