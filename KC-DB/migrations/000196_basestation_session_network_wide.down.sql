-- The previous release resumes every resumable session.

ALTER TABLE basestation_sessions DROP COLUMN IF EXISTS is_network_wide;
