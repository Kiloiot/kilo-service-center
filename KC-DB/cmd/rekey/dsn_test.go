package main

import (
	"testing"

	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The rekey tool's connection string quotes the operator's password like the
// service's own, so a space, quote or backslash in it survives.
func TestDSNFromEnv_QuotesThePassword(t *testing.T) {
	const password = `pa ss'wo\rd`
	t.Setenv("DB_PASSWORD", password)
	t.Setenv("DB_PORT", "5433")

	dsn, err := dsnFromEnv()
	require.NoError(t, err)
	parsed, err := pq.NewConfig(dsn)
	require.NoError(t, err)
	assert.Equal(t, password, parsed.Password)
	assert.Equal(t, uint16(5433), parsed.Port)
}
