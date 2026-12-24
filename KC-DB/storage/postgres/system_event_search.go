package postgres

import (
	"fmt"

	"github.com/lib/pq"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	sqlEventText = `COALESCE(title, '') || ' ' || COALESCE(description, '')`

	// sqlEventNumber matches a number that may be a station's; a payload of eight bytes looks the same.
	sqlEventNumber = `'(?<!payload )\y[0-9A-Fa-f]{16}\y'`
	sqlEventSignal = `'SNR=-?[0-9.]+ dB, RSSI=-?[0-9.]+ dBm'`

	sqlOwnStation = `SELECT 1 FROM basestations st WHERE st.tenant_id = system_events.tenant_id AND encode(st.bs_eui, 'hex') = `

	// sqlNamesForeignStation tells whether an event names, in its text, details or
	// source, a station that is not its own tenant's.
	sqlNamesForeignStation = `EXISTS (SELECT 1 FROM (
			SELECT LOWER(found.number[1]) AS number FROM regexp_matches(` + sqlEventText + `, ` + sqlEventNumber + `, 'g') AS found(number)
			UNION ALL SELECT LOWER(data->>'bsEui')
			UNION ALL SELECT LOWER(source_name) WHERE source_type = 'basestation'
		) AS named
		WHERE named.number NOT IN ('', 'none')
			AND named.number <> LOWER(COALESCE(data->>'epEui', CASE WHEN source_type = 'endpoint' THEN source_name END, ''))
			AND NOT EXISTS (` + sqlOwnStation + `named.number))`

	// sqlSeenEventText is such an event without any station's name, number and
	// signal, but with its endpoint and the tenant's own stations.
	sqlSeenEventText = `event_type || ' '
		|| regexp_replace(regexp_replace(REPLACE(` + sqlEventText + `, COALESCE(data->>'baseStationName', ''), ''),
			` + sqlEventNumber + `, '', 'g'), ` + sqlEventSignal + `, '', 'g')
		|| ' ' || COALESCE(data->>'epEui', '')
		|| ' ' || CASE WHEN source_type = 'basestation' THEN '' ELSE COALESCE(source_name, '') END
		|| ' ' || COALESCE((SELECT string_agg(encode(st.bs_eui, 'hex'), ' ') FROM basestations st
			WHERE st.tenant_id = system_events.tenant_id AND POSITION(encode(st.bs_eui, 'hex') IN
				LOWER(` + sqlEventText + ` || ' ' || COALESCE(data->>'bsEui', '') || ' ' || COALESCE(source_name, ''))) > 0), '')`

	// sqlSeenEventsFmt are the events with the source the viewer may see.
	sqlSeenEventsFmt = `(SELECT system_events.*, %s AS seen_source FROM system_events WHERE %s) AS seen
		GROUP BY event_type, event_code, seen_source`
	// sqlSeenSourceFmt is the source of an event without the number of a station that is not its tenant's.
	sqlSeenSourceFmt = `CASE WHEN source_type = 'basestation' AND event_type <> ALL($%d)
		AND NOT EXISTS (` + sqlOwnStation + `LOWER(source_name)) THEN '' ELSE COALESCE(source_name, '') END`
	sqlWholeSource = `COALESCE(source_name, '')`

	sqlSearchFmt = ` AND searchable_text @@ plainto_tsquery($%d)`

	// sqlSearchedAsSeenFmt keeps what the search ($%[2]d) finds only through a station the event's tenant may not know out of the result.
	sqlSearchedAsSeenFmt = ` AND (event_type = ANY($%[1]d) OR NOT ` + sqlNamesForeignStation + `
		OR to_tsvector('english', ` + sqlSeenEventText + `) @@ plainto_tsquery($%[2]d))`

	sqlOpIDFmt = ` AND data @> jsonb_build_object('opId', $%d::bigint)`
)

// appendEventSearch adds the free-text and opId predicates shared by the
// listing and the count.
func appendEventSearch(query string, args []interface{}, argNum int, filter models.SystemEventFilter) (string, []interface{}, int) {
	if filter.SearchText != "" {
		search := argNum
		query += fmt.Sprintf(sqlSearchFmt, search)
		args = append(args, filter.SearchText)
		argNum++
		if filter.SearchedWholeTypes != nil {
			query += fmt.Sprintf(sqlSearchedAsSeenFmt, argNum, search)
			args = append(args, pq.Array(filter.SearchedWholeTypes))
			argNum++
		}
	}
	if filter.OpID != nil {
		query += fmt.Sprintf(sqlOpIDFmt, argNum)
		args = append(args, *filter.OpID)
		argNum++
	}
	return query, args, argNum
}
