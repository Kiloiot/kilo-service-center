-- The previous release derives what a station lacks from decision times and
-- keeps no per-station record, so the rows are dropped with the table.

DROP TABLE IF EXISTS station_attachments;
ALTER TABLE basestation_sessions DROP COLUMN IF EXISTS synchronized_at;
