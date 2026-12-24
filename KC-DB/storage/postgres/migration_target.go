package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/golang-migrate/migrate/v4"

	"github.com/Kiloiot/kilo-service-center/KC-DB/migrations"
)

// Refusals of a migration request, raised before anything changes.
var (
	ErrDownNeedsTarget         = errors.New("a step back needs a target: give a version or a number of steps")
	ErrDownTargetConflict      = errors.New("a step back takes a version or a number of steps, not both")
	ErrUnknownMigrationVersion = errors.New("migration version is not shipped with this program")
	ErrTargetAboveCurrent      = errors.New("the target version is above the current version")
	ErrDownBelowFirstVersion   = errors.New("the step back would remove every migration")
	ErrMigrationDirty          = errors.New("database is in a dirty migration state")
	ErrDownRefused             = errors.New("the older version cannot keep data the database holds")
)

// Markers around the check a down script makes before its first change.
const (
	downGuardBegin = "-- guard:begin"
	downGuardEnd   = "-- guard:end"
)

var migrationFileName = regexp.MustCompile(`^(\d+)_.+\.(up|down)\.sql$`)

// DownRequest is what a person asked of a step back; zero means not given.
type DownRequest struct {
	To    uint
	Steps int
}

// migrationTargets knows which versions this program ships and decides where
// a request may go. Upgrades and step backs use the same rule.
type migrationTargets struct {
	versions []uint
}

func newMigrationTargets(versions []uint) migrationTargets {
	return migrationTargets{versions: versions}
}

// Directions a migration script's name carries.
const (
	migrationUp   = "up"
	migrationDown = "down"
)

// shippedMigrationVersions lists the versions that have an up and a down script, ascending.
func shippedMigrationVersions() ([]uint, error) {
	entries, err := fs.ReadDir(migrations.MigrationsFS, ".")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapCreateMigrationSource, err)
	}
	ups, downs := map[uint]bool{}, map[uint]bool{}
	for _, entry := range entries {
		version, direction, ok := parseMigrationFileName(entry.Name())
		if !ok {
			continue
		}
		if direction == migrationUp {
			ups[version] = true
		} else {
			downs[version] = true
		}
	}
	var versions []uint
	for version := range ups {
		if downs[version] {
			versions = append(versions, version)
		}
	}
	slices.Sort(versions)
	return versions, nil
}

func parseMigrationFileName(name string) (uint, string, bool) {
	match := migrationFileName.FindStringSubmatch(name)
	if match == nil {
		return 0, "", false
	}
	version, err := strconv.ParseUint(match[1], 10, 32)
	if err != nil {
		return 0, "", false
	}
	return uint(version), match[2], true
}

func (t migrationTargets) known(version uint) bool {
	_, found := slices.BinarySearch(t.versions, version)
	return found
}

// Up accepts a shipped version as the end of an upgrade.
func (t migrationTargets) Up(to uint) error {
	if !t.known(to) {
		return fmt.Errorf("%w: %d", ErrUnknownMigrationVersion, to)
	}
	return nil
}

// Force accepts a shipped version as the one the database is declared to be at.
func (t migrationTargets) Force(version int) error {
	if version < 0 || !t.known(uint(version)) {
		return fmt.Errorf("%w: %d", ErrUnknownMigrationVersion, version)
	}
	return nil
}

// Down returns the version a step back ends at. A request that names no
// target, two targets, an unknown or higher version, or meets a dirty
// database is refused; the version the database is at is a valid, empty step.
func (t migrationTargets) Down(current uint, dirty bool, request DownRequest) (uint, error) {
	switch {
	case dirty:
		return 0, fmt.Errorf(errFmtDatabaseDirty, ErrMigrationDirty, current)
	case request.Steps < 0, request.To == 0 && request.Steps == 0:
		return 0, ErrDownNeedsTarget
	case request.To > 0 && request.Steps > 0:
		return 0, ErrDownTargetConflict
	case !t.known(current):
		return 0, fmt.Errorf(errFmtDatabaseAt, ErrUnknownMigrationVersion, current)
	}
	if request.Steps > 0 {
		position, _ := slices.BinarySearch(t.versions, current)
		if request.Steps > position {
			return 0, fmt.Errorf(errFmtStepsFrom, ErrDownBelowFirstVersion, request.Steps, current)
		}
		return t.versions[position-request.Steps], nil
	}
	if err := t.Up(request.To); err != nil {
		return 0, err
	}
	if request.To > current {
		return 0, fmt.Errorf(errFmtTargetAbove, ErrTargetAboveCurrent, request.To, current)
	}
	return request.To, nil
}

// extractDownGuard returns the check of a down script, the text between its markers.
func extractDownGuard(script string) (string, bool) {
	begin := strings.Index(script, downGuardBegin)
	if begin < 0 {
		return "", false
	}
	rest := script[begin+len(downGuardBegin):]
	end := strings.Index(rest, downGuardEnd)
	if end < 0 {
		return "", false
	}
	return strings.TrimSpace(rest[:end]), true
}

// DownTo steps the schema back to exactly the requested version. Before the
// first script runs, every script on the way makes its check on a read only
// transaction that is rolled back, so a refusal changes nothing and leaves
// the migration state clean.
func (mr *MigrationRunner) DownTo(ctx context.Context, request DownRequest) (uint, error) {
	return mr.stepBack(ctx, request, true)
}

// CheckDownTo answers whether DownTo would step back to the version it returns,
// running the same checks and changing nothing.
func (mr *MigrationRunner) CheckDownTo(ctx context.Context, request DownRequest) (uint, error) {
	return mr.stepBack(ctx, request, false)
}

func (mr *MigrationRunner) stepBack(ctx context.Context, request DownRequest, apply bool) (uint, error) {
	versions, err := shippedMigrationVersions()
	if err != nil {
		return 0, err
	}
	var version uint
	err = mr.withMigrate(ctx, func(m *migrate.Migrate, db *sql.DB) error {
		current, dirty, err := m.Version()
		if err != nil && !errors.Is(err, migrate.ErrNilVersion) {
			return fmt.Errorf("%s: %w", errWrapGetMigrationVersion, err)
		}
		target, err := newMigrationTargets(versions).Down(current, dirty, request)
		if err != nil {
			return err
		}
		if target < current {
			if err := checkDownScripts(ctx, db, versions, target, current); err != nil {
				return err
			}
			if !apply {
				version = target
				return nil
			}
			if err := migrateTo(m, target); err != nil {
				return err
			}
		}
		version, err = cleanVersion(m)
		return err
	})
	if err != nil {
		return 0, err
	}
	return version, nil
}

// checkDownScripts runs the check of every down script that would run, newest first.
func checkDownScripts(ctx context.Context, db *sql.DB, versions []uint, target, current uint) error {
	for _, version := range slices.Backward(versions) {
		if version > current || version <= target {
			continue
		}
		script, err := downScript(version)
		if err != nil {
			return err
		}
		guard, found := extractDownGuard(script)
		if !found {
			continue
		}
		if err := runGuard(ctx, db, guard); err != nil {
			return fmt.Errorf(errFmtDownRefused, ErrDownRefused, version, err)
		}
	}
	return nil
}

func downScript(version uint) (string, error) {
	entries, err := fs.ReadDir(migrations.MigrationsFS, ".")
	if err != nil {
		return "", fmt.Errorf("%s: %w", errWrapCreateMigrationSource, err)
	}
	for _, entry := range entries {
		if found, direction, ok := parseMigrationFileName(entry.Name()); ok && found == version && direction == migrationDown {
			content, err := fs.ReadFile(migrations.MigrationsFS, entry.Name())
			return string(content), err
		}
	}
	return "", fmt.Errorf("%w: %d", ErrUnknownMigrationVersion, version)
}

func runGuard(ctx context.Context, db *sql.DB, guard string) (err error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rollbackIgnoringDone(tx)) }()
	_, err = tx.ExecContext(ctx, guard)
	return err
}

func rollbackIgnoringDone(tx *sql.Tx) error {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return err
	}
	return nil
}
