package certificates

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/grpcservices"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

var errCertGenCrashed = errors.New("certgen crashed")

// caKeyWatchingCertGen runs next after recording the arguments it was given
// and whether the bundle directory held a CA key when certgen started.
func caKeyWatchingCertGen(next CertGenRunner, args *[]string, keyInBundle *bool) CertGenRunner {
	return func(ctx context.Context, path string, genArgs ...string) (string, string, error) {
		*args = genArgs
		if dir := flagValue(genArgs, certGenFlagDir); dir != "" {
			*keyInBundle = *keyInBundle || fileExists(filepath.Join(dir, caKeyFileName))
		}
		return next(ctx, path, genArgs...)
	}
}

func failingCertGen(context.Context, string, ...string) (string, string, error) {
	return "", "", errCertGenCrashed
}

// The CA private key is read in place by certgen and never copied into a
// bundle directory, whether issuance succeeds or certgen fails.
func TestGenerateCertificate_CAKeyNeverEntersTheBundle(t *testing.T) {
	for name, runner := range map[string]CertGenRunner{"success": fakeCertGen(t), "certgen failure": failingCertGen} {
		t.Run(name, func(t *testing.T) {
			svc := newIssuanceTestService(t, &mockBaseStationRepo{bs: &models.BaseStation{ID: 1, TenantID: 42}})
			var args []string
			var keyInBundle bool
			svc.certGen = caKeyWatchingCertGen(runner, &args, &keyInBundle)

			resp, err := svc.GenerateCertificate(testutil.TestContext(), &grpcservices.CertificateRequest{
				BsEUI:        "cafecafecafecafe",
				ValidityDays: 365,
				TenantID:     42,
			})
			if name == "success" {
				require.NoError(t, err)
				assert.NoFileExists(t, filepath.Join(svc.settings.tempDir, resp.DownloadURLs["ca_cert"], caKeyFileName))
				assert.FileExists(t, filepath.Join(svc.settings.tempDir, resp.DownloadURLs["ca_cert"], caCertFileName))
			} else {
				require.ErrorIs(t, err, ErrGenerationFailed)
			}

			assert.False(t, keyInBundle, "the CA key was in the bundle directory while certgen ran")
			assert.Equal(t, filepath.Join(svc.settings.certsDir, caCertFileName), flagValue(args, certGenFlagCACert))
			assert.Equal(t, filepath.Join(svc.settings.certsDir, caKeyFileName), flagValue(args, certGenFlagCAKey))
		})
	}
}

// A missing CA key stops issuance before certgen runs, with the CA key
// sentinel the delivery layer turns into the set-up-the-server message.
func TestGenerateCertificate_MissingCAKeyIsReportedBeforeCertgen(t *testing.T) {
	svc := newIssuanceTestService(t, &mockBaseStationRepo{bs: &models.BaseStation{ID: 1, TenantID: 42}})
	require.NoError(t, os.Remove(filepath.Join(svc.settings.certsDir, caKeyFileName)))
	ran := false
	svc.certGen = func(context.Context, string, ...string) (string, string, error) {
		ran = true
		return "", "", nil
	}

	_, err := svc.GenerateCertificate(testutil.TestContext(), &grpcservices.CertificateRequest{
		BsEUI:        "cafecafecafecafe",
		ValidityDays: 365,
		TenantID:     42,
	})
	require.ErrorIs(t, err, ErrCAKeyRead)
	assert.False(t, ran)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
