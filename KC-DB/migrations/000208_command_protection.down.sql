-- A number once used under an application key must never be used again, and the
-- previous release cannot keep that record. Only endpoints on the new rules use
-- one, and the record outlives them. It also cannot finish an attempt still
-- open. Stepping back refuses while any of them exists.

-- guard:begin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM application_key_counters)
       OR EXISTS (SELECT 1 FROM downlink_transmissions WHERE counter IS NOT NULL) THEN
        RAISE EXCEPTION 'cannot step back: numbers used under an application key are recorded, and the previous release cannot keep them';
    END IF;
    IF EXISTS (SELECT 1 FROM downlink_transmissions WHERE status IN ('prepared', 'handed_over')) THEN
        RAISE EXCEPTION 'an attempt to hand a command to a base station is still open';
    END IF;
END $$;
-- guard:end

DROP TABLE IF EXISTS downlink_transmissions;
DROP TABLE IF EXISTS command_sources;
DROP TABLE IF EXISTS application_key_counters;

ALTER TABLE endpoints DROP COLUMN IF EXISTS app_key_changed_at;

ALTER TABLE downlink_queue
    DROP CONSTRAINT IF EXISTS downlink_queue_hold_reason_check,
    DROP CONSTRAINT IF EXISTS downlink_queue_source_revision_check,
    DROP CONSTRAINT IF EXISTS downlink_queue_source_type_check,
    DROP COLUMN IF EXISTS hold_reason,
    DROP COLUMN IF EXISTS source_revision,
    DROP COLUMN IF EXISTS source_type;
