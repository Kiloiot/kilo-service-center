package postgres

import (
	"context"
	"fmt"

	"github.com/lib/pq"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/pkg/logger"
)

// latestReadingsLookedAt bounds how many of an endpoint's newest readings are
// searched for the one the caller's stations heard, so an endpoint only other
// stations hear never walks its whole history.
const latestReadingsLookedAt = 1000

// sqlLatestPerEndpointFmt reads, of each endpoint asked that the tenant has
// registered, the newest uplink since that registration; %[1]s..%[4]s are the
// bound endpoint list, tenant and look-back bound, and the viewer's-own-stations
// condition. The viewer's stations are collected once; one index descent per
// endpoint reads at most latestReadingsLookedAt readings.
var sqlLatestPerEndpointFmt = `WITH asked AS (
		SELECT e.ep_eui, (EXTRACT(EPOCH FROM e.created_at) * 1000000000)::bigint AS since_rx
		FROM unnest(%[1]s::bytea[]) AS a(ep_eui)
		JOIN endpoints e ON e.tenant_id = %[2]s AND e.ep_eui = a.ep_eui
	), own AS MATERIALIZED (
		SELECT array_agg(bs_eui) AS euis, array_agg(` + unsignedStationNumberExpr + `) AS numbers
		FROM basestations WHERE tenant_id = %[2]s
	)
	SELECT m.* FROM asked a CROSS JOIN own CROSS JOIN LATERAL (
		SELECT ` + ulDataColumns + ` FROM (
			SELECT * FROM messages
			WHERE tenant_id = %[2]s AND command_type = 'ulData' AND ep_eui = a.ep_eui AND rx_time >= a.since_rx
			ORDER BY received_at DESC, id DESC LIMIT %[3]s
		) recent
		WHERE %[4]s
		ORDER BY received_at DESC, id DESC LIMIT 1
	) m`

const (
	// sqlHeardByOwnStation matches a reading a station in own.euis received,
	// as primary receiver or as one of its receptions.
	sqlHeardByOwnStation = `(recent.bs_eui = ANY(own.euis) OR EXISTS (
		SELECT 1 FROM jsonb_array_elements(COALESCE(recent.base_stations, '[]'::jsonb)) heard_rx
		WHERE (heard_rx->>'bsEui')::numeric = ANY(own.numbers)))`
	sqlAnyReading = "true"
)

// LatestUplinkPerEndpoint returns, of each endpoint asked, the newest uplink
// of the tenant since the tenant registered the endpoint; with ownOnly, the
// newest one a station of the tenant heard. Keyed by endpoint EUI; an endpoint
// with none, or one the tenant has not registered, is absent.
func (r *MessageRepository) LatestUplinkPerEndpoint(ctx context.Context, tenantID int64, ownOnly bool, epEuis []uint64) (map[uint64]*mioty.ULDataMessage, error) {
	latest := make(map[uint64]*mioty.ULDataMessage, len(epEuis))
	if len(epEuis) == 0 {
		return latest, nil
	}
	query, args := latestUplinkQuery(tenantID, ownOnly, epEuis)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapListMessages, err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			r.log.Warn(logMsgCloseRowsMessages, logger.FieldError, err)
		}
	}()
	for rows.Next() {
		msg, err := r.scanListedULData(rows)
		if err != nil {
			return nil, err
		}
		latest[msg.EpEui] = msg
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", errWrapIterateMessages, err)
	}
	return latest, nil
}

func latestUplinkQuery(tenantID int64, ownOnly bool, epEuis []uint64) (string, []interface{}) {
	euis := make([][]byte, len(epEuis))
	for i, eui := range epEuis {
		euis[i] = mioty.EUI64Bytes(eui)
	}
	scope := newSQLScope()
	heard := sqlAnyReading
	if ownOnly {
		heard = sqlHeardByOwnStation
	}
	query := fmt.Sprintf(sqlLatestPerEndpointFmt, scope.bind(pq.ByteaArray(euis)), scope.bind(tenantID), scope.bind(latestReadingsLookedAt), heard)
	return query, scope.args
}
