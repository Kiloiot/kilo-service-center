package scaciservices

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/org"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/scaci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
)

const (
	stationCertTenantID = int64(1)
	stationCertAcEUI    = uint64(0xDEADBEEFCAFEBABE)
)

func communityHandshake() scaci.HandshakeService {
	log := logger.NewNop()
	return NewHandshakeService(
		&mockSCACISessionRepository{}, log, org.NewCommunityResolver(stationCertTenantID, uuid.New()),
		stationCertTenantID, false, NewCertificateVerifier(log),
		0x9999888877776666, "KiloCenter", "KC", "sc", "1.0.0", scaci.NewSessionFactory(clock.SystemClock{}),
	)
}

func connectWith(t *testing.T, commonName string) (*scaci.Session, string) {
	t.Helper()
	now := time.Now()
	cert := createTestCert(now.Add(-testCertDay), now.Add(testCertYear),
		[]x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		pkix.Name{CommonName: commonName, Organization: []string{"KiloCenter"}})
	session, _, errToken := communityHandshake().ValidateConnect(testutil.TestContext(),
		&scaci.Connect{Version: scaci.ProtocolVersionString, AcEui: stationCertAcEUI, SnAcUUID: scaci.UUID16{0x01}}, cert)
	return session, errToken
}

func TestValidateConnect_RefusesABaseStationCertificate(t *testing.T) {
	for _, commonName := range []string{"70-B3-D5-9C-D0-00-09-E6", "70b3d59cd00009e6"} {
		t.Run(commonName, func(t *testing.T) {
			session, errToken := connectWith(t, commonName)
			assert.Equal(t, scaci.ErrCertBaseStationIdentity, errToken)
			assert.Nil(t, session)
		})
	}
}

func TestValidateConnect_AcceptsAnApplicationCenterCertificate(t *testing.T) {
	session, errToken := connectWith(t, "kilo-application-center")
	require.Empty(t, errToken)
	require.NotNil(t, session)
	assert.Equal(t, stationCertTenantID, session.TenantID)
	assert.Equal(t, stationCertAcEUI, session.AcEui)
}
