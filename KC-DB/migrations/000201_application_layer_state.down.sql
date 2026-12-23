-- The previous release does not decode protected payloads and keeps no state for them.

DROP TABLE IF EXISTS application_packet_counters;
DROP TABLE IF EXISTS application_session_keys;
DROP INDEX IF EXISTS idx_endpoints_tenant_id_id;
