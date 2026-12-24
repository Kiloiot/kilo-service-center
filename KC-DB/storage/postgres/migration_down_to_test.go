package postgres

import (
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

// migratedRunner returns a runner for an empty database brought to version.
func migratedRunner(t *testing.T, version uint) (*MigrationRunner, *sqlx.DB, func()) {
	t.Helper()
	db, config, cleanup := setupMigrationTestDB(t)
	runner, err := NewMigrationRunner(config, nil)
	require.NoError(t, err)
	reached, err := runner.RunTo(testutil.TestContext(), version)
	require.NoError(t, err)
	require.Equal(t, version, reached)
	return runner, sqlx.NewDb(db, "postgres"), cleanup
}

func requireVersion(t *testing.T, runner *MigrationRunner, want uint, wantDirty bool) {
	t.Helper()
	version, dirty, err := runner.Version(testutil.TestContext())
	require.NoError(t, err)
	assert.Equal(t, want, version)
	assert.Equal(t, wantDirty, dirty)
}

func TestDownTo_StopsExactlyAtTheTarget(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping migration test in short mode")
	}
	runner, db, cleanup := migratedRunner(t, 201)
	defer cleanup()
	ctx := testutil.TestContext()
	atTarget := captureCatalogShape(t, db)

	_, err := runner.RunTo(ctx, 202)
	require.NoError(t, err)
	reached, err := runner.DownTo(ctx, DownRequest{To: 201})
	require.NoError(t, err)

	assert.Equal(t, uint(201), reached)
	requireVersion(t, runner, 201, false)
	assert.Equal(t, atTarget, captureCatalogShape(t, db))

	reached, err = runner.DownTo(ctx, DownRequest{To: 201})
	require.NoError(t, err, "the version it is at is an empty step")
	assert.Equal(t, uint(201), reached)

	reached, err = runner.DownTo(ctx, DownRequest{Steps: 2})
	require.NoError(t, err)
	assert.Equal(t, uint(199), reached, "steps count shipped versions")
	requireVersion(t, runner, 199, false)
}

func TestDownTo_RefusesBeforeAnythingChanges(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping migration test in short mode")
	}
	runner, db, cleanup := migratedRunner(t, 202)
	defer cleanup()
	ctx := testutil.TestContext()
	shape := captureCatalogShape(t, db)

	refused := map[string]struct {
		request DownRequest
		err     error
	}{
		"no target":         {DownRequest{}, ErrDownNeedsTarget},
		"two targets":       {DownRequest{To: 200, Steps: 1}, ErrDownTargetConflict},
		"unknown version":   {DownRequest{To: 24}, ErrUnknownMigrationVersion},
		"above the current": {DownRequest{To: 999}, ErrUnknownMigrationVersion},
		"every step":        {DownRequest{Steps: 1000}, ErrDownBelowFirstVersion},
	}
	for name, tc := range refused {
		t.Run(name, func(t *testing.T) {
			_, err := runner.DownTo(ctx, tc.request)
			require.ErrorIs(t, err, tc.err)
			requireVersion(t, runner, 202, false)
			assert.Equal(t, shape, captureCatalogShape(t, db))
		})
	}

	t.Run("dirty database", func(t *testing.T) {
		_, err := db.Exec(`UPDATE schema_migrations SET dirty = true`)
		require.NoError(t, err)
		defer func() { _, _ = db.Exec(`UPDATE schema_migrations SET dirty = false`) }()
		_, err = runner.DownTo(ctx, DownRequest{To: 200})
		require.ErrorIs(t, err, ErrMigrationDirty)
		requireVersion(t, runner, 202, true)
		assert.Equal(t, shape, captureCatalogShape(t, db))
	})
}

func TestRunTo_RefusesAnUnshippedVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping migration test in short mode")
	}
	runner, _, cleanup := migratedRunner(t, 30)
	defer cleanup()
	_, err := runner.RunTo(testutil.TestContext(), 24)
	require.ErrorIs(t, err, ErrUnknownMigrationVersion)
	requireVersion(t, runner, 30, false)
}

// scalar runs a query that returns one value.
func scalar[T any](t *testing.T, db *sqlx.DB, query string, args ...any) T {
	t.Helper()
	var value T
	require.NoError(t, db.Get(&value, query, args...))
	return value
}

func TestCheckDownTo_AnswersLikeDownToButChangesNothing(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping migration test in short mode")
	}
	runner, db, cleanup := migratedRunner(t, 202)
	defer cleanup()
	ctx := testutil.TestContext()
	shape := captureCatalogShape(t, db)

	target, err := runner.CheckDownTo(ctx, DownRequest{To: 201})
	require.NoError(t, err)
	assert.Equal(t, uint(201), target)
	requireVersion(t, runner, 202, false)
	assert.Equal(t, shape, captureCatalogShape(t, db))

	_, err = runner.CheckDownTo(ctx, DownRequest{})
	require.ErrorIs(t, err, ErrDownNeedsTarget)

	_, err = runner.CheckDownTo(ctx, DownRequest{To: 24})
	require.ErrorIs(t, err, ErrUnknownMigrationVersion)
}
