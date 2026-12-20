package interceptors

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	grpcconst "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

const (
	testDirectPeer      = "192.0.2.44"
	testForwardedClient = "198.51.100.7"
	testPeerPort        = 40000
	testDirectPeerV6    = "2001:db8:5:6::9"
	testDirectPeerV6Key = "2001:db8:5:6::/64"
)

// callFrom is a call from peer presenting the given metadata.
func callFrom(peerIP string, pairs ...string) context.Context {
	ctx := peer.NewContext(testutil.TestContext(), &peer.Peer{Addr: &net.TCPAddr{IP: net.ParseIP(peerIP), Port: testPeerPort}})
	return metadata.NewIncomingContext(ctx, metadata.Pairs(pairs...))
}

func clientAddressSeen(ctx context.Context, t *testing.T, interceptor *ClientAddressInterceptor) string {
	t.Helper()
	var seen string
	_, err := interceptor.UnaryInterceptor()(ctx, nil, &grpc.UnaryServerInfo{FullMethod: pb.IdentityService_Login_FullMethodName},
		func(ctx context.Context, _ interface{}) (interface{}, error) {
			seen, _ = pkgcontext.GetClientAddress(ctx)
			return nil, nil
		})
	require.NoError(t, err)
	return seen
}

func TestClientAddress_TrustsTheGatewayHeaderOnlyFromAnAuthenticatedPeer(t *testing.T) {
	interceptor := NewClientAddressInterceptor(testPeerSecret)

	assert.Equal(t, testForwardedClient, clientAddressSeen(callFrom(testDirectPeer,
		grpcconst.MetadataKeyInternalPeerSecret, testPeerSecret,
		grpcconst.MetadataKeyInternalClientAddress, testForwardedClient), t, interceptor))

	assert.Equal(t, testDirectPeer, clientAddressSeen(callFrom(testDirectPeer,
		grpcconst.MetadataKeyInternalPeerSecret, testWrongPeerSecret,
		grpcconst.MetadataKeyInternalClientAddress, testForwardedClient), t, interceptor), "a caller without the secret is its own peer")

	assert.Equal(t, testDirectPeer, clientAddressSeen(callFrom(testDirectPeer,
		grpcconst.MetadataKeyInternalClientAddress, testForwardedClient), t, interceptor))
}

func TestClientAddress_FallsBackToThePeerKey(t *testing.T) {
	interceptor := NewClientAddressInterceptor(testPeerSecret)

	assert.Equal(t, testDirectPeer, clientAddressSeen(callFrom(testDirectPeer,
		grpcconst.MetadataKeyInternalPeerSecret, testPeerSecret), t, interceptor), "an authenticated peer that names no client is the client")
	assert.Equal(t, testDirectPeerV6Key, clientAddressSeen(callFrom(testDirectPeerV6), t, interceptor))
}

func TestClientAddress_StreamCarriesTheAddress(t *testing.T) {
	interceptor := NewClientAddressInterceptor(testPeerSecret)
	stream := &contextServerStream{ctx: callFrom(testDirectPeer)}

	var seen string
	err := interceptor.StreamInterceptor()(nil, stream, &grpc.StreamServerInfo{}, func(_ interface{}, ss grpc.ServerStream) error {
		seen, _ = pkgcontext.GetClientAddress(ss.Context())
		return nil
	})

	require.NoError(t, err)
	assert.Equal(t, testDirectPeer, seen)
}
