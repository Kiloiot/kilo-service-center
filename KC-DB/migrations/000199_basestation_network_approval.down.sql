-- The previous release sends every station every tenant's attachments.

COMMENT ON COLUMN basestation_sessions.is_network_wide IS
    'Session begun while every base station is sent every tenant''s attachments; only such a session is resumed';

ALTER TABLE basestations DROP COLUMN IF EXISTS is_network_approved;
