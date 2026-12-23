-- Every base station serves every device of the shared radio network.
--
-- Every station that completed its handshake is sent every tenant's
-- attachments again, whichever tenant registered it; no approval decides it.
-- basestation_sessions.is_network_wide keeps the rule of migration 000196:
-- every new session is network-wide, and only a network-wide session is
-- resumed.

ALTER TABLE basestations DROP COLUMN IF EXISTS is_network_approved;

COMMENT ON COLUMN basestation_sessions.is_network_wide IS
    'Session begun while every base station is sent every tenant''s attachments; only such a session is resumed';
