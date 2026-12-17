-- Mark the base station sessions begun while every station is sent every
-- tenant's attachments, and resume only those.
--
-- Earlier releases sent a station only its own tenant's attachments. A
-- resumed station keeps the attachments it held and is sent only those
-- decided while it was away (BSSCI §1, §3.8), so a session begun under the
-- earlier rule would never receive other tenants' endpoints. Such a session
-- is not resumed: the station's next connect starts a new session, discards
-- its state and is sent every attachment, and the downlinks it held return to
-- pending.
--
-- Existing rows, and rows a previous release's process still writes during
-- the upgrade, take the default false; this release writes true.

ALTER TABLE basestation_sessions
    ADD COLUMN IF NOT EXISTS is_network_wide BOOLEAN NOT NULL DEFAULT false;

COMMENT ON COLUMN basestation_sessions.is_network_wide IS
    'Session begun while every base station is sent every tenant''s attachments; only such a session is resumed';
