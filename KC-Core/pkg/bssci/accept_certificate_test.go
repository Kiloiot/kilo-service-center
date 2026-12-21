package bssci

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/crypto"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/nettransport"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

const (
	acceptStationEUI     = uint64(0x70B3D59CD00009E6)
	acceptStationCN      = "70-B3-D5-9C-D0-00-09-E6"
	acceptDeletedCN      = "70-B3-D5-9C-D0-00-09-E7"
	acceptServerName     = "kilocenter.test"
	acceptStationTenant  = int64(7)
	acceptMaxPending     = 8
	acceptHandshakeLimit = 5 * time.Second
	acceptPollInterval   = 50 * time.Millisecond
	acceptDialTimeout    = 5 * time.Second
	// acceptClosedWithin is far below the connection establishment timeout,
	// so a close within it happened at accept and not at the connect window.
	acceptClosedWithin = 2 * time.Second
	acceptOpenFor      = 300 * time.Millisecond
	acceptFileMode     = 0o600
)

// acceptPKI is a throwaway CA, a server leaf on disk and client leaves that
// all pass the TLS handshake.
type acceptPKI struct {
	files  nettransport.TLSFiles
	caPool *x509.CertPool
	issue  func(cn string, usage x509.ExtKeyUsage) tls.Certificate
}

func newAcceptPKI(t *testing.T) *acceptPKI {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "bssci-accept-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	require.NoError(t, err)
	caCert, err := x509.ParseCertificate(caDER)
	require.NoError(t, err)

	serial := int64(1)
	issuePEM := func(cn string, usage x509.ExtKeyUsage) ([]byte, []byte) {
		serial++
		key, keyErr := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, keyErr)
		template := &x509.Certificate{
			SerialNumber: big.NewInt(serial),
			Subject:      pkix.Name{CommonName: cn},
			DNSNames:     []string{acceptServerName},
			NotBefore:    time.Now().Add(-time.Hour),
			NotAfter:     time.Now().Add(time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{usage},
		}
		der, certErr := x509.CreateCertificate(rand.Reader, template, caCert, &key.PublicKey, caKey)
		require.NoError(t, certErr)
		keyDER, marshalErr := x509.MarshalECPrivateKey(key)
		require.NoError(t, marshalErr)
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
			pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	}
	dir := t.TempDir()
	files := nettransport.TLSFiles{
		Cert: filepath.Join(dir, "server.crt"),
		Key:  filepath.Join(dir, "server.key"),
		CA:   filepath.Join(dir, "ca.crt"),
	}
	serverCert, serverKey := issuePEM(acceptServerName, x509.ExtKeyUsageServerAuth)
	require.NoError(t, os.WriteFile(files.Cert, serverCert, acceptFileMode))
	require.NoError(t, os.WriteFile(files.Key, serverKey, acceptFileMode))
	require.NoError(t, os.WriteFile(files.CA, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), acceptFileMode))

	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	return &acceptPKI{files: files, caPool: pool, issue: func(cn string, usage x509.ExtKeyUsage) tls.Certificate {
		certPEM, keyPEM := issuePEM(cn, usage)
		pair, pairErr := tls.X509KeyPair(certPEM, keyPEM)
		require.NoError(t, pairErr)
		return pair
	}}
}

// stationIdentities resolves the registered station's certificate common
// name like the community resolver does and reports any other station name as
// unregistered.
type stationIdentities struct{}

func (stationIdentities) ResolveCertificateIdentity(_ context.Context, cert *x509.Certificate) (CertificateIdentity, error) {
	if cert.Subject.CommonName != acceptStationCN {
		return CertificateIdentity{}, fmt.Errorf("%w: %s", ErrCertificateStationUnconfirmed, cert.Subject.CommonName)
	}
	eui := acceptStationEUI
	return CertificateIdentity{TenantID: acceptStationTenant, SubjectEUI: &eui}, nil
}

// startAcceptServer serves base station connections through a real
// mutual-TLS listener, the registered station holding current.
func startAcceptServer(t *testing.T, pki *acceptPKI, current tls.Certificate, strict bool) string {
	t.Helper()
	log := logger.NewNop()
	sessionSvc, downlinkSvc, statusSvc, _, broadcaster, queueSerializer, auditLogger, tenantResolver, storage := CreateTestServices(log, nil)
	server := NewTestServer(log, storage, nil, 1,
		sessionSvc, downlinkSvc, statusSvc, interopConnectionService{}, broadcaster,
		queueSerializer, auditLogger, tenantResolver)
	server.config = &Config{
		MessageEncoding:       EncodingMessagePack,
		OrgEnforcementEnabled: strict,
		ServiceCenterEUI:      interopSCEui,
		Vendor:                "v", Model: "m", Name: "n", SoftwareVersion: "1.0.0",
	}
	server.certIdentityResolver = stationIdentities{}
	bindStationCertificates(t, server, &fakeBSDirectory{station: RegisteredBaseStation{
		ID: 1, TenantID: acceptStationTenant, EUI: acceptStationEUI,
		TLSCertFingerprint: crypto.CertFingerprintSHA256(current.Certificate[0]),
	}})
	ctx, cancel := context.WithCancel(testutil.TestContext())
	server.ctx, server.cancel = ctx, cancel

	listener := nettransport.NewListener(nettransport.ListenerConfig{
		Name:             "BSSCI-TEST",
		Addr:             "127.0.0.1:0",
		Files:            pki.files,
		CertPollInterval: acceptPollInterval,
		Admission:        nettransport.AdmissionLimits{MaxPending: acceptMaxPending, HandshakeTimeout: acceptHandshakeLimit, MaxPendingPerSource: acceptMaxPending},
	}, log, func(conn net.Conn, established func()) {
		server.wg.Add(1)
		server.handleConnection(conn, established)
	})
	require.NoError(t, listener.Start(ctx))
	t.Cleanup(func() {
		cancel()
		listener.Stop()
	})
	return listener.Addr().String()
}

func dialAccept(t *testing.T, pki *acceptPKI, addr string, cert tls.Certificate) *tls.Conn {
	t.Helper()
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: acceptDialTimeout}, "tcp", addr, &tls.Config{
		RootCAs:      pki.caPool,
		Certificates: []tls.Certificate{cert},
		ServerName:   acceptServerName,
		MinVersion:   tls.VersionTLS12,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// closedBeforeConnect reports whether the server closed conn, without a
// connect having been sent, within limit.
func closedBeforeConnect(conn net.Conn, limit time.Duration) bool {
	if err := conn.SetReadDeadline(time.Now().Add(limit)); err != nil {
		return false
	}
	_, err := conn.Read(make([]byte, 1))
	var netErr net.Error
	return err != nil && (!errors.As(err, &netErr) || !netErr.Timeout())
}

// A certificate the CA signed but that is no longer a station's current one,
// or that names a deleted station, holds no admission slot until the connect
// window ends: the connection closes at accept, in either edition.
func TestBSSCIAcceptClosesCertificatesThatAreNotAStationsCurrentOne(t *testing.T) {
	for _, mode := range []struct {
		name   string
		strict bool
	}{{"strict", true}, {"community", false}} {
		t.Run(mode.name, func(t *testing.T) {
			pki := newAcceptPKI(t)
			current := pki.issue(acceptStationCN, x509.ExtKeyUsageClientAuth)
			superseded := pki.issue(acceptStationCN, x509.ExtKeyUsageClientAuth)
			deleted := pki.issue(acceptDeletedCN, x509.ExtKeyUsageClientAuth)
			addr := startAcceptServer(t, pki, current, mode.strict)

			assert.True(t, closedBeforeConnect(dialAccept(t, pki, addr, superseded), acceptClosedWithin),
				"a superseded certificate kept its connection")
			assert.True(t, closedBeforeConnect(dialAccept(t, pki, addr, deleted), acceptClosedWithin),
				"a certificate of a deleted station kept its connection")
			assert.False(t, closedBeforeConnect(dialAccept(t, pki, addr, current), acceptOpenFor),
				"the station's current certificate must reach its connect")
		})
	}
}

func TestCheckStationCertificate(t *testing.T) {
	current, currentPEM := makeEnforcementCert(t, acceptStationCN)
	other, _ := makeEnforcementCert(t, acceptStationCN)
	fingerprint := crypto.CertFingerprintSHA256(current.Raw)
	tests := []struct {
		name    string
		station RegisteredBaseStation
		getErr  error
		cert    *x509.Certificate
		refused bool
	}{
		{name: "the registered fingerprint", station: RegisteredBaseStation{TLSCertFingerprint: fingerprint}, cert: current},
		{name: "a superseded certificate", station: RegisteredBaseStation{TLSCertFingerprint: fingerprint}, cert: other, refused: true},
		{name: "the stored certificate before its fingerprint", station: RegisteredBaseStation{TLSCertificate: currentPEM}, cert: current},
		{name: "another than the stored certificate", station: RegisteredBaseStation{TLSCertificate: currentPEM}, cert: other, refused: true},
		{name: "a station with no certificate yet", cert: other},
		{name: "a station that cannot be looked up", getErr: errDbDown, cert: current, refused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			directory := &fakeBSDirectory{station: tt.station, getErr: tt.getErr}
			binder, err := NewStationCertificateBinder(directory, logger.NewNop())
			require.NoError(t, err)

			err = binder.CheckStationCertificate(testutil.TestContext(), acceptStationEUI, tt.cert)

			assert.Equal(t, tt.refused, err != nil, "%v", err)
			assert.Zero(t, directory.backfillCalls, "the check at accept pins nothing")
		})
	}
}
