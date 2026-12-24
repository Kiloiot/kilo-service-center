-- Export for the mioty device report. Read only: it counts and classifies, and
-- never selects key bytes, key check values or reading content. One statement
-- reads one snapshot of the database, so every line belongs together.
--
-- Version 1 of the export format: one JSON object per line, in this order:
-- header, column, table, tenant, device_model, blueprint, endpoint, counter,
-- traffic, commands, stations, application_center, holds, end. The end line carries
-- the count of every type; an export without it, or with other counts, is
-- incomplete.
--
-- A holds line counts, per owning company, what keeps the older version from
-- stepping back; a table the schema does not have gives null, never zero.
--
-- A table or column this version of the schema does not have is written as
-- not available and never read. Tables of releases newer than 201 are counted
-- but their content is not classified.
WITH
optional_columns AS (
    SELECT name, EXISTS (
               SELECT 1 FROM information_schema.columns c
               WHERE c.table_schema = current_schema() AND c.table_name || '.' || c.column_name = name) AS available
    FROM unnest(ARRAY[
        'tenants.is_snapshot_only_decoding',
        'endpoints.setup_number',
        'endpoints.session_number',
        'endpoints.application_key_status',
        'endpoints.rules_status'
    ]) AS name
),
optional_tables AS (
    SELECT name, to_regclass(name) IS NOT NULL AS available
    FROM unnest(ARRAY[
        'application_packet_counters',
        'application_session_keys',
        'endpoint_activations',
        'pending_joins',
        'uplink_transmissions',
        'uplink_candidates',
        'station_operation_results',
        'packet_counter_states',
        'used_packet_counters',
        'application_key_counters',
        'command_sources',
        'downlink_transmissions',
        'station_attachments'
    ]) AS name
),
table_lines AS (
    SELECT jsonb_build_object('type', 'table', 'name', t.name, 'available', t.available,
        'rows', CASE WHEN t.available THEN (xpath('/table/row/n/text()',
                query_to_xml(format('SELECT count(*) AS n FROM %I', t.name), false, false, '')))[1]::text::bigint END) AS j
    FROM optional_tables t
),
column_lines AS (
    SELECT jsonb_build_object('type', 'column', 'name', name, 'available', available) AS j FROM optional_columns
),
tenant_lines AS (
    SELECT jsonb_build_object('type', 'tenant', 'id', t.id, 'name', t.name,
        'snapshot_only', (to_jsonb(t) -> 'is_snapshot_only_decoding')) AS j
    FROM tenants t
),
model_lines AS (
    SELECT jsonb_build_object('type', 'device_model', 'id', m.id) AS j FROM device_models m
),
blueprint_lines AS (
    SELECT jsonb_build_object('type', 'blueprint', 'id', b.id, 'device_model_id', b.device_model_id,
        'tenant_id', b.tenant_id, 'is_system', b.is_system, 'version', b.version,
        'type_eui', encode(b.type_eui, 'hex'), 'is_default', b.is_default,
        'created_at', b.created_at, 'spec', b.spec_json) AS j
    FROM blueprints b
),
endpoint_lines AS (
    SELECT jsonb_build_object('type', 'endpoint', 'id', e.id, 'tenant_id', e.tenant_id,
        'owner_tenant_id', e.owner_tenant_id, 'eui', encode(e.ep_eui, 'hex'), 'name', e.name,
        'bidi', e.bidi, 'pre_attach', e.pre_attach, 'type_eui', encode(e.type_eui, 'hex'),
        'device_model_id', e.device_model_id, 'snapshot', e.blueprint_snapshot,
        'network_key_stored', coalesce(octet_length(e.nwk_key), 0) > 0,
        'application_key_stored', coalesce(octet_length(e.app_key), 0) > 0,
        'radio_attach', coalesce(octet_length(e.sign), 0) > 0,
        'active_sessions', (SELECT count(*) FROM endpoint_sessions s WHERE s.endpoint_id = e.id AND s.status = 'active'),
        'ep_status', e.ep_status,
        'has_joined_session', EXISTS (SELECT 1 FROM endpoint_sessions s
            WHERE s.endpoint_id = e.id AND s.status = 'active' AND s.session_key IS NOT NULL),
        'setup_number', to_jsonb(e) -> 'setup_number',
        'session_number', to_jsonb(e) -> 'session_number',
        'application_key_status', to_jsonb(e) -> 'application_key_status',
        'rules_status', to_jsonb(e) -> 'rules_status') AS j
    FROM endpoints e
),
counter_rows AS (
    SELECT x.* FROM (
        SELECT query_to_xml('SELECT endpoint_id, counter_kind, counter, packet_cnt, rx_time FROM application_packet_counters',
                            false, false, '') AS doc
        WHERE to_regclass('application_packet_counters') IS NOT NULL) q,
        XMLTABLE('/table/row' PASSING q.doc COLUMNS endpoint_id bigint, counter_kind text, counter bigint,
                 packet_cnt bigint, rx_time bigint) x
),
counter_lines AS (
    SELECT jsonb_build_object('type', 'counter', 'endpoint_id', endpoint_id, 'kind', counter_kind,
        'counter', counter, 'packet_cnt', packet_cnt, 'rx_time', rx_time) AS j
    FROM counter_rows
),
readings AS (
    SELECT tenant_id, ep_eui, rx_time,
           rx_time - lag(rx_time) OVER (PARTITION BY tenant_id, ep_eui ORDER BY rx_time) AS gap_ns
    FROM messages WHERE NOT duplicate AND rx_time IS NOT NULL
),
reading_totals AS (
    SELECT tenant_id, ep_eui, count(*) AS readings, min(rx_time) AS first_rx_ns, max(rx_time) AS last_rx_ns,
           percentile_cont(0.5) WITHIN GROUP (ORDER BY gap_ns) FILTER (WHERE gap_ns IS NOT NULL) AS median_gap_ns,
           min(gap_ns) FILTER (WHERE gap_ns > 0) AS shortest_gap_ns
    FROM readings GROUP BY tenant_id, ep_eui
),
busiest_minute AS (
    SELECT tenant_id, ep_eui, max(readings) AS peak_per_minute
    FROM (SELECT tenant_id, ep_eui, rx_time / 60000000000 AS minute, count(*) AS readings
          FROM readings GROUP BY tenant_id, ep_eui, minute) per_minute
    GROUP BY tenant_id, ep_eui
),
latest_reading AS (
    SELECT DISTINCT ON (tenant_id, ep_eui) tenant_id, ep_eui, packet_cnt, rx_time, decode_status, format
    FROM messages WHERE NOT duplicate AND rx_time IS NOT NULL
    ORDER BY tenant_id, ep_eui, rx_time DESC, received_at DESC NULLS LAST
),
archived_readings AS (
    SELECT tenant_id, ep_eui, count(*) AS archived FROM messages_archive GROUP BY tenant_id, ep_eui
),
stored_copies AS (
    SELECT tenant_id, ep_eui, count(*) AS copies FROM messages WHERE duplicate OR rx_time IS NULL GROUP BY tenant_id, ep_eui
),
traffic_lines AS (
    SELECT jsonb_build_object('type', 'traffic', 'endpoint_id', e.id, 'readings', coalesce(r.readings, 0),
        'archived_readings', coalesce(a.archived, 0), 'other_copies', coalesce(c.copies, 0), 'first_rx_ns', r.first_rx_ns, 'last_rx_ns', r.last_rx_ns,
        'median_gap_ns', r.median_gap_ns, 'shortest_gap_ns', r.shortest_gap_ns, 'peak_per_minute', m.peak_per_minute,
        'latest_packet_cnt', l.packet_cnt, 'latest_rx_time', l.rx_time,
        'latest_decode_status', l.decode_status, 'latest_format', l.format) AS j
    FROM endpoints e
    LEFT JOIN reading_totals r ON r.tenant_id = e.tenant_id AND r.ep_eui = e.ep_eui
    LEFT JOIN busiest_minute m ON m.tenant_id = e.tenant_id AND m.ep_eui = e.ep_eui
    LEFT JOIN latest_reading l ON l.tenant_id = e.tenant_id AND l.ep_eui = e.ep_eui
    LEFT JOIN archived_readings a ON a.tenant_id = e.tenant_id AND a.ep_eui = e.ep_eui
    LEFT JOIN stored_copies c ON c.tenant_id = e.tenant_id AND c.ep_eui = e.ep_eui
    WHERE coalesce(r.readings, a.archived, c.copies) IS NOT NULL
),
command_lines AS (
    SELECT jsonb_build_object('type', 'commands', 'endpoint_id', e.id,
        'waiting_in_server', count(*) FILTER (WHERE q.status IN ('pending', 'scheduled')),
        'reserved', count(*) FILTER (WHERE q.status = 'reserved'),
        'held_by_station', count(*) FILTER (WHERE q.status = 'queued'),
        'uncertain', count(*) FILTER (WHERE q.status = 'revoking'),
        'being_sent', count(*) FILTER (WHERE q.status = 'transmitted'),
        'at_offline_station', count(*) FILTER (WHERE q.status IN ('reserved', 'queued', 'revoking', 'transmitted')
                                                AND q.bs_eui IS NOT NULL AND coalesce(NOT b.is_online, true))) AS j
    FROM endpoints e
    JOIN downlink_queue q ON q.tenant_id = e.tenant_id AND q.ep_eui = e.ep_eui
        AND q.status IN ('pending', 'scheduled', 'reserved', 'queued', 'revoking', 'transmitted')
    LEFT JOIN basestations b ON b.bs_eui = q.bs_eui
    GROUP BY e.id
),
station_lines AS (
    SELECT jsonb_build_object('type', 'stations', 'tenant_id', tenant_id, 'total', count(*),
        'online', count(*) FILTER (WHERE is_online)) AS j
    FROM basestations GROUP BY tenant_id
),
application_center_lines AS (
    SELECT jsonb_build_object('type', 'application_center', 'tenant_id', tenant_id, 'eui', encode(ac_eui, 'hex'),
        'status', status, 'connected_at', connected_at, 'last_heartbeat', last_heartbeat,
        'disconnected_at', disconnected_at) AS j
    FROM (SELECT DISTINCT ON (tenant_id, ac_eui) tenant_id, ac_eui, status, connected_at, last_heartbeat, disconnected_at
          FROM scaci_sessions ORDER BY tenant_id, ac_eui, created_at DESC) latest
),
hold_defs AS (
    SELECT * FROM (VALUES
        ('open_joins', 'pending_joins', 'SELECT tenant_id AS owner_id, count(*) AS n FROM pending_joins
            WHERE status = ''reserved'' GROUP BY 1'),
        ('open_transmissions', 'uplink_transmissions', 'SELECT tenant_id AS owner_id, count(*) AS n FROM uplink_transmissions
            WHERE status = ''open'' GROUP BY 1'),
        ('waiting_acknowledgments', 'uplink_transmissions', 'SELECT tenant_id AS owner_id, count(*) AS n FROM uplink_transmissions
            WHERE ack_channels IS NOT NULL GROUP BY 1'),
        ('uncompleted_station_results', 'station_operation_results', 'SELECT tenant_id AS owner_id, count(*) AS n
            FROM station_operation_results GROUP BY 1'),
        ('used_network_counters', 'used_packet_counters', 'SELECT h.tenant_id AS owner_id, count(*) AS n FROM (
                SELECT u.tenant_id, u.endpoint_id, max(u.block_index * 1024 + g.n) AS highest
                FROM used_packet_counters u CROSS JOIN LATERAL generate_series(0, 1023) AS g(n)
                WHERE get_bit(u.bitmap, g.n) = 1 GROUP BY u.tenant_id, u.endpoint_id) h
            JOIN application_packet_counters c ON c.endpoint_id = h.endpoint_id AND c.counter_kind = ''network''
            WHERE h.highest > c.counter GROUP BY 1'),
        ('protected_commands_sent', 'downlink_transmissions', 'SELECT tenant_id AS owner_id, count(*) AS n FROM downlink_transmissions
            WHERE counter IS NOT NULL GROUP BY 1'),
        ('open_attempts', 'downlink_transmissions', 'SELECT tenant_id AS owner_id, count(*) AS n FROM downlink_transmissions
            WHERE status IN (''prepared'', ''handed_over'') GROUP BY 1')
    ) AS v(hold, tbl, query)
),
hold_rows AS (
    SELECT q.hold, x.owner_id, x.n FROM (
        SELECT hold, query_to_xml(query, false, false, '') AS doc FROM hold_defs WHERE to_regclass(tbl) IS NOT NULL) q,
        XMLTABLE('/table/row' PASSING q.doc COLUMNS owner_id bigint, n bigint) x
),
holds_lines AS (
    SELECT jsonb_build_object('type', 'holds', 'tenant_id', t.id) || (
        SELECT jsonb_object_agg(d.hold, CASE WHEN to_regclass(d.tbl) IS NOT NULL
            THEN coalesce((SELECT sum(h.n) FROM hold_rows h WHERE h.hold = d.hold AND h.owner_id = t.id), 0) END)
        FROM hold_defs d) AS j
    FROM tenants t
),
version_line AS (
    SELECT jsonb_build_object('type', 'header', 'format_version', 1, 'schema_version', version, 'schema_dirty', dirty,
        'exported_at', transaction_timestamp()) AS j
    FROM schema_migrations
)
SELECT line FROM (
    SELECT 0 AS section, j::text AS line FROM version_line
    UNION ALL SELECT 1, j::text FROM column_lines
    UNION ALL SELECT 2, j::text FROM table_lines
    UNION ALL SELECT 3, j::text FROM tenant_lines
    UNION ALL SELECT 4, j::text FROM model_lines
    UNION ALL SELECT 5, j::text FROM blueprint_lines
    UNION ALL SELECT 6, j::text FROM endpoint_lines
    UNION ALL SELECT 7, j::text FROM counter_lines
    UNION ALL SELECT 8, j::text FROM traffic_lines
    UNION ALL SELECT 9, j::text FROM command_lines
    UNION ALL SELECT 10, j::text FROM station_lines
    UNION ALL SELECT 11, j::text FROM application_center_lines
    UNION ALL SELECT 12, j::text FROM holds_lines
    UNION ALL SELECT 99, jsonb_build_object('type', 'end', 'counts', jsonb_build_object(
        'column', (SELECT count(*) FROM column_lines),
        'table', (SELECT count(*) FROM table_lines),
        'tenant', (SELECT count(*) FROM tenant_lines),
        'device_model', (SELECT count(*) FROM model_lines),
        'blueprint', (SELECT count(*) FROM blueprint_lines),
        'endpoint', (SELECT count(*) FROM endpoint_lines),
        'counter', (SELECT count(*) FROM counter_lines),
        'traffic', (SELECT count(*) FROM traffic_lines),
        'commands', (SELECT count(*) FROM command_lines),
        'stations', (SELECT count(*) FROM station_lines),
        'application_center', (SELECT count(*) FROM application_center_lines),
        'holds', (SELECT count(*) FROM holds_lines)))::text
) lines
ORDER BY section, line;
