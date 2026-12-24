package postgres

import (
	"context"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// unsignedStationFmt reads a station's EUI bytes as the unsigned number a
// reception stores: the bigint read is negative when the first byte's top
// bit is set.
const unsignedStationFmt = `(('x' || encode(%[1]s, 'hex'))::bit(64)::bigint::numeric
		+ CASE WHEN get_byte(%[1]s, 0) >= 128 THEN 18446744073709551616 ELSE 0 END)`

// unsignedStationNumberExpr is that number for the bs_eui column.
var unsignedStationNumberExpr = fmt.Sprintf(unsignedStationFmt, "bs_eui")

// sqlOwnSignalFmt joins, to every message of the messages table, the signal
// of the reception the tenant %[1]s may see: the primary reception when its
// station is the tenant's, else the strongest by SNR among the tenant's
// stations; a message with no list of receptions counts as heard by its
// primary station. No row, so NULL signal, when no station of the tenant heard it.
const sqlOwnSignalFmt = ` LEFT JOIN LATERAL (
	SELECT heard.rssi, heard.snr FROM (
		SELECT (rx.reception->>'rssi')::double precision AS rssi, (rx.reception->>'snr')::double precision AS snr,
			((rx.reception->>'bsEui')::numeric = ` + `%[2]s` + `) AS is_primary
		FROM jsonb_array_elements(COALESCE(messages.base_stations, '[]'::jsonb)) AS rx(reception)
		WHERE EXISTS (SELECT 1 FROM basestations st WHERE st.tenant_id = %[1]s
			AND (rx.reception->>'bsEui')::numeric = ` + `%[3]s` + `)
		UNION ALL
		SELECT messages.rssi, messages.snr, true
		WHERE jsonb_array_length(COALESCE(messages.base_stations, '[]'::jsonb)) = 0
			AND EXISTS (SELECT 1 FROM basestations st WHERE st.tenant_id = %[1]s AND st.bs_eui = messages.bs_eui)
	) heard ORDER BY heard.is_primary DESC, heard.snr DESC LIMIT 1
) own_signal ON true`

// Qualified columns the figures and the station filters read.
const (
	colMessageStation = "messages.bs_eui"
	colMessageRSSI    = "messages.rssi"
	colMessageSNR     = "messages.snr"
	colOwnStation     = "st.bs_eui"
	colHeardByStation = "heard_by.bs_eui"
	colOwnSignalRSSI  = "own_signal.rssi"
	colOwnSignalSNR   = "own_signal.snr"
)

// signalColumns are the signal columns and the join a figure reads them from.
type signalColumns struct {
	join      string
	rssi, snr string
}

// signalOf is where the figures of the tenant read the signal: the
// reception of the tenant's own stations, or for the system administrator
// the primary reception. tenant is the SQL expression binding the tenant.
func signalOf(ctx context.Context, tenant string) signalColumns {
	if mioty.EveryReception(ctx) {
		return signalColumns{rssi: colMessageRSSI, snr: colMessageSNR}
	}
	return signalColumns{
		join: fmt.Sprintf(sqlOwnSignalFmt, tenant,
			fmt.Sprintf(unsignedStationFmt, colMessageStation), fmt.Sprintf(unsignedStationFmt, colOwnStation)),
		rssi: colOwnSignalRSSI, snr: colOwnSignalSNR,
	}
}
