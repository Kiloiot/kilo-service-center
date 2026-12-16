package grpc

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"io"
	"math/big"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/protobuf/proto"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/config"
	grpcerrors "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

const (
	testProtocolListen      = "127.0.0.1:0"
	testProtocolCallTimeout = 5 * time.Second
	testProtocolCertTTL     = time.Hour
	testProtocolCertSerial  = 1
	testTLSEnabled          = true
	testHTTP1Major          = 1
	testGRPCWebFrameHeader  = 5
	testGRPCWebDataFrame    = 0
	testSchemeHTTP          = "http://"
	testSchemeHTTPS         = "https://"
)

var testProtocolHostIP = net.IPv4(127, 0, 0, 1)

// Native gRPC over HTTP/2 (prior knowledge without TLS, ALPN with TLS) and
// gRPC-web over HTTP/1.1 share KC-Core's listener.
func TestCreateHTTPServer_ServesHTTP2GRPCAndHTTP1GRPCWeb(t *testing.T) {
	for _, tlsEnabled := range []bool{testTLSDisabled, testTLSEnabled} {
		server := createHTTPServer(healthServer(), Config{
			GRPCWeb: config.GRPCWebConfig{
				Enabled:        testGRPCWebEnabled,
				AllowedOrigins: []string{testOrigin},
				AllowedMethods: config.GRPCWebDefaultAllowedMethods,
			},
			EnableTLS: tlsEnabled,
		}, logger.Get())
		lis, err := net.Listen("tcp", testProtocolListen)
		require.NoError(t, err)
		grpcCreds, httpClient, scheme := insecure.NewCredentials(), &http.Client{}, testSchemeHTTP
		if tlsEnabled {
			cert, roots := selfSignedCertificate(t)
			server.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
			clientTLS := &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
			grpcCreds, scheme = credentials.NewTLS(clientTLS), testSchemeHTTPS
			httpClient = &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}}
			go func() { _ = server.ServeTLS(lis, "", "") }()
		} else {
			go func() { _ = server.Serve(lis) }()
		}
		t.Cleanup(func() { _ = server.Close() })

		ctx, cancel := testutil.TestContextWithTimeout(testProtocolCallTimeout)
		t.Cleanup(cancel)
		conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(grpcCreds))
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close() })
		native, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})
		require.NoError(t, err, "native gRPC over HTTP/2, TLS %v", tlsEnabled)
		require.Equal(t, healthpb.HealthCheckResponse_SERVING, native.GetStatus())

		require.Equal(t, healthpb.HealthCheckResponse_SERVING,
			grpcWebHealthCheck(t, httpClient, scheme+lis.Addr().String()), "gRPC-web over HTTP/1.1, TLS %v", tlsEnabled)
	}
}

func healthServer() *grpc.Server {
	server := grpc.NewServer()
	healthpb.RegisterHealthServer(server, health.NewServer())
	return server
}

func grpcWebHealthCheck(t *testing.T, client *http.Client, baseURL string) healthpb.HealthCheckResponse_ServingStatus {
	t.Helper()
	ctx, cancel := testutil.TestContextWithTimeout(testProtocolCallTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+healthpb.Health_Check_FullMethodName,
		bytes.NewReader(make([]byte, testGRPCWebFrameHeader)))
	require.NoError(t, err)
	req.Header.Set(grpcerrors.HeaderContentType, testContentTypeGRPCWeb)
	req.Header.Set(grpcerrors.HeaderOrigin, testOrigin)
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, testHTTP1Major, resp.ProtoMajor)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	header := make([]byte, testGRPCWebFrameHeader)
	_, err = io.ReadFull(resp.Body, header)
	require.NoError(t, err)
	require.Equal(t, byte(testGRPCWebDataFrame), header[0])
	payload := make([]byte, binary.BigEndian.Uint32(header[1:]))
	_, err = io.ReadFull(resp.Body, payload)
	require.NoError(t, err)
	var out healthpb.HealthCheckResponse
	require.NoError(t, proto.Unmarshal(payload, &out))
	return out.GetStatus()
}

func selfSignedCertificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(testProtocolCertSerial),
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(testProtocolCertTTL),
		IPAddresses:  []net.IP{testProtocolHostIP},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	parsed, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, roots
}
