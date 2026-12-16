package main

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runAsCertgenEnv makes the test binary run certgen's main instead of the
// tests, so a test can drive the real command line.
const runAsCertgenEnv = "KILOCENTER_CERTGEN_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runAsCertgenEnv) != "" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runCertgen(t *testing.T, args ...string) {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.Command(exe, args...) // #nosec G204 - the test binary itself
	cmd.Env = append(os.Environ(), runAsCertgenEnv+"=1")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

// A client certificate is signed with the CA named by -ca-cert and -ca-key,
// read where it lies: the output directory receives the client pair only.
func TestClientOnly_SignsWithTheCAFilesNamedByFlag(t *testing.T) {
	caDir := t.TempDir()
	runCertgen(t, "-dir", caDir, "-ca-only", "-ca-years", "1")

	outDir := t.TempDir()
	runCertgen(t, "-dir", outDir, "-client-only", "-client", testPublicName, "-days", "1",
		"-ca-cert", filepath.Join(caDir, fileCACert), "-ca-key", filepath.Join(caDir, fileCAKey))

	entries, err := os.ReadDir(outDir)
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	assert.ElementsMatch(t, []string{fileClientCert, fileClientKey}, names)

	caCert, _, err := loadCA(filepath.Join(caDir, fileCACert), filepath.Join(caDir, fileCAKey))
	require.NoError(t, err)
	clientCert := readCertificateFile(t, filepath.Join(outDir, fileClientCert))
	require.NoError(t, clientCert.CheckSignatureFrom(caCert))
}

// Renewing the server certificate reads the CA from the flags too.
func TestServerOnly_SignsWithTheCAFilesNamedByFlag(t *testing.T) {
	caDir := t.TempDir()
	runCertgen(t, "-dir", caDir, "-ca-only", "-ca-years", "1")

	outDir := t.TempDir()
	runCertgen(t, "-dir", outDir, "-server-only", "-server", testPublicName, "-days", "1",
		"-ca-cert", filepath.Join(caDir, fileCACert), "-ca-key", filepath.Join(caDir, fileCAKey))

	caCert, _, err := loadCA(filepath.Join(caDir, fileCACert), filepath.Join(caDir, fileCAKey))
	require.NoError(t, err)
	require.NoError(t, readCertificateFile(t, filepath.Join(outDir, fileServerCert)).CheckSignatureFrom(caCert))
	assert.NoFileExists(t, filepath.Join(outDir, fileCAKey))
}

func readCertificateFile(t *testing.T, path string) *x509.Certificate {
	t.Helper()
	data, err := os.ReadFile(path) // #nosec G304 - test temp directory
	require.NoError(t, err)
	block, _ := pem.Decode(data)
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	return cert
}
