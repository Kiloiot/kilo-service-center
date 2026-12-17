package main

import (
	"crypto/x509"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// minSerialBits is the CA/Browser Forum floor for serial entropy.
const minSerialBits = 64

// Certificates issued back to back, and every renewal, carry distinct
// unpredictable serials: a reused serial lets a revocation list or a pinned
// serial confuse two certificates.
func TestIssuedCertificates_HaveDistinctRandomSerials(t *testing.T) {
	caCert, caKey, err := generateCA(testCAYears)
	require.NoError(t, err)

	firstClient, _, err := generateClientCert(caCert, caKey, testPublicName, testServerDays)
	require.NoError(t, err)
	secondClient, _, err := generateClientCert(caCert, caKey, testPublicName, testServerDays)
	require.NoError(t, err)
	firstServer, _, err := generateServerCert(caCert, caKey, testPublicName, nil, testServerDays)
	require.NoError(t, err)
	renewedServer, _, err := generateServerCert(caCert, caKey, testPublicName, nil, testServerDays)
	require.NoError(t, err)

	seen := map[string]bool{}
	for _, cert := range []*x509.Certificate{caCert, firstClient, secondClient, firstServer, renewedServer} {
		serial := cert.SerialNumber
		assert.Positive(t, serial.Sign(), cert.Subject.CommonName)
		assert.GreaterOrEqual(t, serial.BitLen(), minSerialBits, "serial %s", serial)
		assert.False(t, seen[serial.String()], "serial %s reused", serial)
		seen[serial.String()] = true
	}
}

func TestNewSerial_FitsTwentyOctets(t *testing.T) {
	for range 64 {
		serial, err := newSerial()
		require.NoError(t, err)
		assert.Positive(t, serial.Sign())
		assert.LessOrEqual(t, len(serial.Bytes()), maxSerialOctets)
	}
}
