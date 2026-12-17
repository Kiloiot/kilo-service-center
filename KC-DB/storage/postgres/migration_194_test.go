package postgres

import (
	"database/sql"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const migrationExternalProvider uint = 194

func (h *migrationHarness) seedExternalUser(email string, subject interface{}) uuid.UUID {
	h.t.Helper()
	id := uuid.New()
	h.exec(`INSERT INTO identity.users (id, email, email_verified, is_active, external_id) VALUES ($1, $2, true, true, $3)`,
		id, email, subject)
	return id
}

func (h *migrationHarness) providerOf(id uuid.UUID) *string {
	h.t.Helper()
	var provider *string
	require.NoError(h.t, h.db.QueryRow(`SELECT external_provider_type FROM public.users WHERE id = $1`, id).Scan(&provider))
	return provider
}

// validateUsersExternalProvider: migration 000194 links an account to the
// provider and the subject together.
func validateUsersExternalProvider(t *testing.T, db *sql.DB) {
	var dataType, nullable string
	require.NoError(t, db.QueryRow(`SELECT data_type, is_nullable FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'users' AND column_name = 'external_provider_type'`).Scan(&dataType, &nullable))
	assert.Equal(t, "character varying", dataType)
	assert.Equal(t, "YES", nullable)
	var index string
	require.NoError(t, db.QueryRow(`SELECT indexdef FROM pg_indexes WHERE indexname = 'uq_users_external_identity'`).Scan(&index))
	assert.Contains(t, index, "UNIQUE INDEX")
	assert.Contains(t, index, "NULLS NOT DISTINCT")
	var oldUnique int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM pg_constraint WHERE conname = 'users_external_id_key'`).Scan(&oldUnique))
	assert.Zero(t, oldUnique, "the subject alone is no longer unique")
}

// TestMigration194LinksAccountsToProviderAndSubject: existing links keep their
// subject without a provider, the same subject may then be linked once per
// provider, and the downgrade restores one account per subject.
func TestMigration194LinksAccountsToProviderAndSubject(t *testing.T) {
	h := newMigrationHarness(t)
	h.migrateTo(migrationExternalProvider - 1)
	linked := h.seedExternalUser("linked@example.com", "subject-1")
	local := h.seedExternalUser("local@example.com", nil)

	h.migrateTo(migrationExternalProvider)

	assert.Nil(t, h.providerOf(linked), "the provider of an existing link is not recorded")
	assert.Nil(t, h.providerOf(local))
	insert := func(subject, provider interface{}) error {
		_, err := h.db.Exec(`INSERT INTO identity.users (id, email, is_active, external_id, external_provider_type)
			VALUES ($1, $2, true, $3, $4)`, uuid.New(), uuid.NewString()+"@example.com", subject, provider)
		return err
	}
	require.NoError(t, insert("subject-1", "oidc"))
	require.NoError(t, insert("subject-1", "oauth2"), "the same subject from another provider is another identity")
	assert.Error(t, insert("subject-1", "oidc"), "one account per provider and subject")
	assert.Error(t, insert("subject-1", nil), "one unrecorded link per subject")
	assert.Error(t, insert("subject-2", "saml"), "only known providers")
	assert.Error(t, insert(nil, "oidc"), "a provider needs a subject")
	require.NoError(t, insert(nil, nil), "accounts without an external identity are unconstrained")
	require.NoError(t, insert(nil, nil))

	h.exec(`DELETE FROM identity.users WHERE external_provider_type IS NOT NULL`)
	h.stepDown()
	assert.Equal(t, int64(0), h.queryInt(`SELECT count(*) FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'users' AND column_name = 'external_provider_type'`))
	_, err := h.db.Exec(`INSERT INTO identity.users (id, email, is_active, external_id) VALUES ($1, 'dup@example.com', true, 'subject-1')`, uuid.New())
	assert.Error(t, err, "the downgrade restores one account per subject")
	h.migrateTo(migrationExternalProvider)
}
