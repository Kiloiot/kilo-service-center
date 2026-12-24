package postgres

import (
	"fmt"
	"slices"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

// firstGuardedDownVersion is the first migration whose down script refuses
// instead of losing what the previous release cannot keep.
const firstGuardedDownVersion uint = 201

// downLoss is data a down script's previous release cannot keep.
type downLoss struct {
	name string
	// seed puts the data in at the script's own version.
	seed func(t *testing.T, db *sqlx.DB)
}

// downCase proves one down script. A script either keeps everything the
// previous release can read or refuses before its first change; every
// migration from firstGuardedDownVersion on needs a case, registered by the
// test file of its own line with registerDownCase.
//
// What each script must refuse on (the previous release cannot rebuild it):
//   - 202 endpoint_activation: a draining or active endpoint, an approval, an
//     erased application key (setup and session numbers are rebuilt and never refuse)
//   - 201 application_layer_state: a used packet counter, a session key chain
//   - 203 pending_joins: an open join
//   - 204 uplink_transmissions, uplink_candidates, station_operation_results,
//     packet_counter_states, used_packet_counters: a transmission not yet settled, a result the station
//     has not completed, a used network number above the previous release's own counter
//   - 205 messages, messages_archive: exact text the previous column cannot hold
//   - 206 station_attachments: nothing (an older version sends its attachments again)
//   - 207 latest reading index: nothing
//   - 208 application_key_counters, command_sources, downlink_transmissions, downlink_queue columns:
//     a number used under an application key, an open attempt
type downCase struct {
	// keepsEverything marks a script that never refuses: it needs no check and no loss, only the kept data.
	keepsEverything bool
	losses          []downLoss
	// resetLosses removes what the losses seeded.
	resetLosses string
	// keep seeds data the previous release keeps.
	keep func(t *testing.T, db *sqlx.DB)
	// keepProtected seeds data under the application counters of release 201 that the older release keeps
	// only as far as 201: a step back below 201 refuses on it, so a rehearsal of that step leaves it out.
	keepProtected func(t *testing.T, db *sqlx.DB)
	// kept is an ordered query over what the previous release keeps.
	kept string
}

var downCases = map[uint]downCase{}

// registerDownCase registers the case of one down script; a second case for a version is a mistake.
func registerDownCase(version uint, c downCase) {
	if _, taken := downCases[version]; taken {
		panic(fmt.Sprintf("down case %d registered twice", version))
	}
	downCases[version] = c
}

func fingerprint(t *testing.T, db *sqlx.DB, query string) string {
	t.Helper()
	return scalar[string](t, db, `SELECT coalesce(jsonb_agg(to_jsonb(q)), '[]'::jsonb)::text FROM (`+query+`) q`)
}

func TestEveryDownScriptKeepsEverythingOrRefuses(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping migration test in short mode")
	}
	versions, err := shippedMigrationVersions()
	require.NoError(t, err)
	for i, version := range versions {
		if version < firstGuardedDownVersion {
			continue
		}
		t.Run(fmt.Sprintf("%06d", version), func(t *testing.T) {
			script, err := downScript(version)
			require.NoError(t, err)
			c, found := downCases[version]
			require.True(t, found, "down script %06d has no case: register one with registerDownCase", version)
			if c.keepsEverything {
				_, hasGuard := extractDownGuard(script)
				require.False(t, hasGuard, "down script %06d is declared to never refuse", version)
				require.Empty(t, c.losses)
			} else {
				require.True(t, guardPrecedesChanges(script), "down script %06d must check before its first change", version)
				guard, hasGuard := extractDownGuard(script)
				require.True(t, hasGuard && guard != "", "down script %06d has no check between %s and %s", version, downGuardBegin, downGuardEnd)
				require.NotEmpty(t, c.losses, "down script %06d needs at least one loss it refuses", version)
			}

			runner, db, cleanup := migratedRunner(t, version)
			defer cleanup()
			previous := versions[i-1]
			ctx := testutil.TestContext()
			shape := captureCatalogShape(t, db)

			for _, loss := range c.losses {
				t.Run("refuses "+loss.name, func(t *testing.T) {
					loss.seed(t, db)
					_, err := runner.DownTo(ctx, DownRequest{To: previous})
					require.ErrorIs(t, err, ErrDownRefused)
					requireVersion(t, runner, version, false)
					assert.Equal(t, shape, captureCatalogShape(t, db), "a refusal changes nothing")
					_, err = db.Exec(c.resetLosses)
					require.NoError(t, err)
				})
			}

			t.Run("keeps what the previous release reads", func(t *testing.T) {
				c.keep(t, db)
				if c.keepProtected != nil {
					c.keepProtected(t, db)
				}
				before := fingerprint(t, db, c.kept)
				require.NotEqual(t, "[]", before, "the case keeps no data, so it proves nothing")
				reached, err := runner.DownTo(ctx, DownRequest{To: previous})
				require.NoError(t, err)
				assert.Equal(t, previous, reached)
				requireVersion(t, runner, previous, false)
				assert.Equal(t, before, fingerprint(t, db, c.kept))
			})
		})
	}
	assert.True(t, slices.Contains(versions, firstGuardedDownVersion))
}
