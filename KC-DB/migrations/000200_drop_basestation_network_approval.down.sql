-- The previous release approves base stations for the shared network, every
-- station starting not approved.

ALTER TABLE basestations
    ADD COLUMN IF NOT EXISTS is_network_approved BOOLEAN NOT NULL DEFAULT false;

COMMENT ON COLUMN basestations.is_network_approved IS
    'Approved by a system administrator for the shared network: sent the attachments of every tenant, otherwise only its own tenant''s';

COMMENT ON COLUMN basestation_sessions.is_network_wide IS
    'Session begun while its base station was approved for the shared network; resumed only while the approval still matches';
