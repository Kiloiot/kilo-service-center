-- The previous release does not decode protected payloads and keeps no state for them.
--
-- A used packet counter or a session key chain cannot be rebuilt; stepping back
-- refuses while either exists, because a later upgrade would accept counters
-- the database has already used.

-- guard:begin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM application_packet_counters) THEN
        RAISE EXCEPTION 'used packet counters exist';
    END IF;
    IF EXISTS (SELECT 1 FROM application_session_keys) THEN
        RAISE EXCEPTION 'application session keys exist';
    END IF;
END $$;
-- guard:end

DROP TABLE IF EXISTS application_packet_counters;
DROP TABLE IF EXISTS application_session_keys;
DROP INDEX IF EXISTS idx_endpoints_tenant_id_id;
