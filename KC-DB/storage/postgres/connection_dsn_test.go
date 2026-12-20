package postgres

import (
	"testing"

	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dsnTestPassword holds a space, a single quote and a backslash, each of
// which ends or escapes an unquoted keyword/value connection string value.
const dsnTestPassword = `pa ss'wo\rd`

const (
	dsnTestHost = "db.local"
	dsnTestPort = 5432
)

// Every value is quoted and escaped per libpq rules, so a password cannot end
// its value early or smuggle in another keyword.
func TestOptionsDSN_QuotesAndEscapesValues(t *testing.T) {
	dsn := Options{
		Host:     dsnTestHost,
		Port:     dsnTestPort,
		Database: "kilocenter",
		Username: "kilo center",
		Password: dsnTestPassword,
		SSLMode:  "disable",
	}.DSN()

	assert.Equal(t, `host='db.local' port=5432 user='kilo center' password='pa ss\'wo\\rd' dbname='kilocenter' sslmode='disable'`, dsn)
	parsed, err := pq.NewConfig(dsn)
	require.NoError(t, err)
	assert.Equal(t, dsnTestPassword, parsed.Password)
	assert.Equal(t, "kilo center", parsed.User)
	assert.Equal(t, "kilocenter", parsed.Database)
}

// An unquoted value never carried surrounding whitespace, so settings stored
// with a stray tab or newline keep connecting as the same user.
func TestOptionsDSN_DropsSurroundingWhitespace(t *testing.T) {
	dsn := Options{
		Host:     " " + dsnTestHost + "\n",
		Port:     dsnTestPort,
		Database: "kilocenter ",
		Username: "kilo-center-dev\t",
		Password: "\t" + dsnTestPassword + "\n",
		SSLMode:  "disable\r\n",
	}.DSN()

	parsed, err := pq.NewConfig(dsn)
	require.NoError(t, err)
	assert.Equal(t, "kilo-center-dev", parsed.User)
	assert.Equal(t, dsnTestPassword, parsed.Password)
	assert.Equal(t, "kilocenter", parsed.Database)
	assert.Equal(t, dsnTestHost, parsed.Host)
}
