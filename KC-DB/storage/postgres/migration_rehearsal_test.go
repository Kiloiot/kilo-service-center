package postgres

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

// rehearsalTargets are the older versions a release may be rolled back to: the last version before
// the new rules, and the last version before the foundation of the repair.
var rehearsalTargets = []uint{201, 192}

func newestShippedVersion(t *testing.T) uint {
	t.Helper()
	versions, err := shippedMigrationVersions()
	require.NoError(t, err)
	return versions[len(versions)-1]
}

// guardedVersionsAbove lists the versions with a registered case that a step back to target passes.
func guardedVersionsAbove(target uint) []uint {
	var versions []uint
	for version := range downCases {
		if version > target {
			versions = append(versions, version)
		}
	}
	slices.Sort(versions)
	return versions
}

// TestRehearsal_StepBackFromTheNewestVersionKeepsEverythingOrRefuses goes from a database at the newest
// version, filled with synthetic data, down to each older version in one command.
func TestRehearsal_StepBackFromTheNewestVersionKeepsEverythingOrRefuses(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping migration test in short mode")
	}
	newest := newestShippedVersion(t)
	for _, target := range rehearsalTargets {
		t.Run(fmt.Sprintf("to %d", target), func(t *testing.T) {
			t.Run("refuses before the first change for every loss", func(t *testing.T) {
				runner, db, cleanup := migratedRunner(t, newest)
				defer cleanup()
				shape := captureCatalogShape(t, db)
				for _, version := range guardedVersionsAbove(target) {
					c := downCases[version]
					for _, loss := range c.losses {
						t.Run(fmt.Sprintf("%06d %s", version, loss.name), func(t *testing.T) {
							loss.seed(t, db)
							_, err := runner.DownTo(testutil.TestContext(), DownRequest{To: target})
							require.ErrorIs(t, err, ErrDownRefused)
							requireVersion(t, runner, newest, false)
							assert.Equal(t, shape, captureCatalogShape(t, db), "a refusal changes nothing")
							_, err = db.Exec(c.resetLosses)
							require.NoError(t, err)
						})
					}
				}
			})
			t.Run("keeps what the older version reads", func(t *testing.T) {
				runner, db, cleanup := migratedRunner(t, newest)
				defer cleanup()
				before := map[uint]string{}
				for _, version := range guardedVersionsAbove(target) {
					downCases[version].keep(t, db)
					if protected := downCases[version].keepProtected; protected != nil && target >= firstGuardedDownVersion {
						protected(t, db)
					}
				}
				for _, version := range guardedVersionsAbove(target) {
					before[version] = fingerprint(t, db, downCases[version].kept)
				}
				reached, err := runner.DownTo(testutil.TestContext(), DownRequest{To: target})
				require.NoError(t, err)
				assert.Equal(t, target, reached)
				requireVersion(t, runner, target, false)
				for version, want := range before {
					assert.Equal(t, want, fingerprint(t, db, downCases[version].kept), "version %06d", version)
				}
			})
		})
	}
}
