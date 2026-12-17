package postgres

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

// injectedColumn is a field-map key that would rewrite the statement if it
// reached the SET clause.
const injectedColumn = "name = 'x', tenant_id"

// Every field-map update refuses a key outside its table's updatable columns
// before any SQL reaches the database.
func TestFieldMapUpdates_RefuseUnknownColumns(t *testing.T) {
	updates := func() map[string]interface{} { return map[string]interface{}{injectedColumn: 1} }
	cases := map[string]func(ctx context.Context, db *sqlx.DB) error{
		"tenants": func(ctx context.Context, db *sqlx.DB) error {
			_, err := NewTenantRepository(db).UpdateTenant(ctx, 1, updates())
			return err
		},
		"organizations": func(ctx context.Context, db *sqlx.DB) error {
			return NewOrganizationRepository(db, logger.Get()).Update(ctx, uuid.New(), 1, updates())
		},
		"basestations": func(ctx context.Context, db *sqlx.DB) error {
			return NewBaseStationRepository(db, clock.SystemClock{}, logger.Get()).Update(ctx, 1, 1, updates())
		},
		"ce_installation": func(ctx context.Context, db *sqlx.DB) error {
			return NewCEInstallationRepository(db).Update(ctx, updates())
		},
	}
	for table, update := range cases {
		t.Run(table, func(t *testing.T) {
			sqlDB, mock, err := sqlmock.New()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })

			err = update(testutil.TestContext(), sqlx.NewDb(sqlDB, "postgres"))
			require.ErrorIs(t, err, storage.ErrUnknownUpdateColumn)
			assert.Contains(t, err.Error(), injectedColumn)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// Assignments follow the statement's leading arguments in column order, and
// the row's update time is always refreshed.
func TestSetClause_NumbersAfterTheLeadingArguments(t *testing.T) {
	columns := newUpdatableColumns("name", "description")
	clause, args, err := columns.setClause(map[string]interface{}{"name": "n", "description": "d"}, int64(7), int64(9))
	require.NoError(t, err)
	assert.Equal(t, "description = $3, name = $4, updated_at = NOW()", clause)
	assert.Equal(t, []interface{}{int64(7), int64(9), "d", "n"}, args)
}
