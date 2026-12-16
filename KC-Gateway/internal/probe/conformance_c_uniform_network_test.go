//go:build integration

package probe

import (
	"database/sql"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	sqlEndpointCount        = `SELECT COUNT(*) FROM endpoints WHERE ep_eui = $1`
	sqlEndpointRows         = `SELECT tenant_id, COALESCE(last_attached_bs_eui, ''::bytea) FROM endpoints WHERE ep_eui = $1`
	sqlMessageTenants       = `SELECT COUNT(*) FILTER (WHERE tenant_id <> $2), COUNT(*) FROM messages WHERE ep_eui = $1`
	sqlEventsNamingEndpoint = `SELECT COUNT(*) FROM system_events WHERE tenant_id = $1
		AND (title || ' ' || COALESCE(description, '') || ' ' || COALESCE(source_name, '') || ' ' || COALESCE(data::text, '')) ILIKE '%' || $2 || '%'`
	roamingUplinkCounter uint32 = 1
)

func euiBytes(eui uint64) []byte { return binary.BigEndian.AppendUint64(nil, eui) }

// C19 BSSCI §3.8, RADIO §3.7.1.2: all base stations of a service center form
// one radio network, so a station of another tenant connecting is sent the
// attachment of a pre-attached endpoint; the endpoint's uplink through it is
// stored for the owner only, the owner's endpoint names that station as the
// one that last heard it, and the station's tenant gets no row and no event
// about the endpoint.
func TestConformanceC19_StationOfAnotherTenantServesTheEndpoint(t *testing.T) {
	ep := newEndpoint(t, tenantPrimary, preAttached)
	roamer := connectServing(t, stationRoamer, ep)
	requireRsp(t, roamer.request(t, ulDataMsg(ep, roamingUplinkCounter, []byte{0x01})), cmdULData)
	require.NotNil(t, messageWithCounter(storedMessages(t, tenantPrimary, ep.eui), roamingUplinkCounter), "uplink not stored under the owner")

	db, err := sql.Open("postgres", stackEnv(t, envDBDSN))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	require.True(t, eventually(func() bool {
		var tenant int64
		var lastHeardBy []byte
		row := db.QueryRow(sqlEndpointRows, euiBytes(ep.eui))
		return row.Scan(&tenant, &lastHeardBy) == nil && tenant == tenantPrimary && string(lastHeardBy) == string(euiBytes(stationRoamer.eui))
	}), "the owner's endpoint row names the station that delivered the uplink")
	var rows int
	require.NoError(t, db.QueryRow(sqlEndpointCount, euiBytes(ep.eui)).Scan(&rows))
	require.Equal(t, 1, rows, "no endpoint row is created for the station's tenant")

	var foreign, total int
	require.NoError(t, db.QueryRow(sqlMessageTenants, euiBytes(ep.eui), tenantPrimary).Scan(&foreign, &total))
	require.Positive(t, total)
	require.Zero(t, foreign, "every protocol row of the endpoint belongs to its owner")

	var events int
	require.NoError(t, db.QueryRow(sqlEventsNamingEndpoint, tenantSecondary, euiHex(ep.eui)).Scan(&events))
	require.Zero(t, events, "the station's tenant is shown no event naming the endpoint")
}
