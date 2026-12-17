package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/protobuf/proto"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/config"
	grpcconst "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

const (
	testProtocolCallTimeout = 5 * time.Second
	testHTTP1Major          = 1
	testHTTPScheme          = "http://"
)

// Cleartext clients reach the gateway by HTTP/2 prior knowledge (grpc-go, Envoy)
// and by HTTP/1.1 gRPC-web (nginx, the Vite proxy) on one listener.
func TestHTTPServer_ServesPriorKnowledgeHTTP2AndHTTP1GRPCWeb(t *testing.T) {
	proxied := grpc.NewServer()
	healthpb.RegisterHealthServer(proxied, health.NewServer())
	cfg := &config.Config{}
	cfg.GRPC.Web.Enabled = grpcWebOn
	cfg.GRPC.Web.AllowAllOrigins = grpcWebOn
	lis, err := net.Listen("tcp", testUpstreamListen)
	require.NoError(t, err)
	server := newHTTPServer(cfg, logger.NewNop(), proxied)
	go func() { _ = server.Serve(lis) }()
	t.Cleanup(func() { _ = server.Close() })

	ctx, cancel := testutil.TestContextWithTimeout(testProtocolCallTimeout)
	t.Cleanup(cancel)

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	native, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})
	require.NoError(t, err, "native gRPC over cleartext HTTP/2 by prior knowledge")
	require.Equal(t, healthpb.HealthCheckResponse_SERVING, native.GetStatus())

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, testHTTPScheme+lis.Addr().String()+healthpb.Health_Check_FullMethodName,
		bytes.NewReader(make([]byte, testGRPCWebFrameHeader)))
	require.NoError(t, err)
	req.Header.Set(grpcconst.HeaderContentType, testGRPCWebContentType)
	resp, err := (&http.Client{}).Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	require.Equal(t, testHTTP1Major, resp.ProtoMajor)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	header := make([]byte, testGRPCWebFrameHeader)
	_, err = io.ReadFull(resp.Body, header)
	require.NoError(t, err)
	require.Equal(t, byte(testGRPCWebDataFrame), header[0])
	payload := make([]byte, binary.BigEndian.Uint32(header[1:]))
	_, err = io.ReadFull(resp.Body, payload)
	require.NoError(t, err)
	var web healthpb.HealthCheckResponse
	require.NoError(t, proto.Unmarshal(payload, &web))
	require.Equal(t, healthpb.HealthCheckResponse_SERVING, web.GetStatus(), "gRPC-web over HTTP/1.1")
}
