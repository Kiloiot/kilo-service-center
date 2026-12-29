package postgres

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fiveVersions has a gap, like the shipped list.
var fiveVersions = []uint{1, 2, 5, 6, 9}

func TestMigrationTargets_DownResolvesExactlyOneTarget(t *testing.T) {
	targets := newMigrationTargets(fiveVersions)
	cases := []struct {
		name    string
		current uint
		dirty   bool
		request DownRequest
		want    uint
		err     error
	}{
		{"to an earlier version", 9, false, DownRequest{To: 5}, 5, nil},
		{"to the version it is at", 5, false, DownRequest{To: 5}, 5, nil},
		{"steps count shipped versions, not numbers", 9, false, DownRequest{Steps: 2}, 5, nil},
		{"no target", 9, false, DownRequest{}, 0, ErrDownNeedsTarget},
		{"both targets", 9, false, DownRequest{To: 5, Steps: 1}, 0, ErrDownTargetConflict},
		{"a version nobody shipped", 9, false, DownRequest{To: 4}, 0, ErrUnknownMigrationVersion},
		{"above the current version", 5, false, DownRequest{To: 6}, 0, ErrTargetAboveCurrent},
		{"a dirty database", 9, true, DownRequest{To: 5}, 0, ErrMigrationDirty},
		{"a negative step count", 9, false, DownRequest{Steps: -1}, 0, ErrDownNeedsTarget},
		{"a negative step count beside a version", 9, false, DownRequest{To: 5, Steps: -1}, 0, ErrDownNeedsTarget},
		{"more steps than versions below", 9, false, DownRequest{Steps: 5}, 0, ErrDownBelowFirstVersion},
		{"a database this program does not ship", 7, false, DownRequest{To: 5}, 0, ErrUnknownMigrationVersion},
		{"an empty database", 0, false, DownRequest{To: 1}, 0, ErrUnknownMigrationVersion},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := targets.Down(tc.current, tc.dirty, tc.request)
			if tc.err != nil {
				require.ErrorIs(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestMigrationTargets_UpRefusesAnUnknownVersion(t *testing.T) {
	targets := newMigrationTargets(fiveVersions)
	require.NoError(t, targets.Up(6))
	assert.ErrorIs(t, targets.Up(7), ErrUnknownMigrationVersion)
}

func TestMigrationTargets_ForceRefusesAVersionNobodyShipped(t *testing.T) {
	targets := newMigrationTargets(fiveVersions)
	require.NoError(t, targets.Force(6))
	for _, version := range []int{-1, 0, 7} {
		assert.ErrorIs(t, targets.Force(version), ErrUnknownMigrationVersion, version)
	}
}

func TestShippedVersions_ComeFromTheEmbeddedMigrations(t *testing.T) {
	versions, err := shippedMigrationVersions()
	require.NoError(t, err)
	require.NotEmpty(t, versions)
	assert.Equal(t, uint(1), versions[0])
	assert.Contains(t, versions, uint(202))
	for i := 1; i < len(versions); i++ {
		assert.Less(t, versions[i-1], versions[i])
	}
}

func TestDownGuard_IsTheTextBetweenTheMarkers(t *testing.T) {
	script := "-- why\n" + downGuardBegin + "\nDO $$ BEGIN END $$;\n" + downGuardEnd + "\nDROP TABLE t;\n"
	guard, ok := extractDownGuard(script)
	require.True(t, ok)
	assert.Equal(t, "DO $$ BEGIN END $$;", guard)

	_, ok = extractDownGuard("DROP TABLE t;")
	assert.False(t, ok)
	_, ok = extractDownGuard(downGuardBegin + "\nDO $$ BEGIN END $$;\n")
	assert.False(t, ok, "a guard without its end marker is not a guard")
}

func TestDownGuard_MustComeBeforeTheFirstStatement(t *testing.T) {
	assert.True(t, guardPrecedesChanges("-- a\n\n"+downGuardBegin+"\nDO $$ BEGIN END $$;\n"+downGuardEnd+"\nDROP TABLE t;"))
	assert.False(t, guardPrecedesChanges("DROP TABLE t;\n"+downGuardBegin+"\nDO $$ BEGIN END $$;\n"+downGuardEnd))
	assert.False(t, guardPrecedesChanges("DROP TABLE t;"))
}

const sqlLineComment = "--"

// guardPrecedesChanges reports whether only blank lines and comments stand before the guard.
func guardPrecedesChanges(script string) bool {
	begin := strings.Index(script, downGuardBegin)
	if begin < 0 {
		return false
	}
	for _, line := range strings.Split(script[:begin], "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, sqlLineComment) {
			return false
		}
	}
	return true
}
