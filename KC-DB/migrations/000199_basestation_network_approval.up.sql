-- Approve base stations for the shared radio network.
--
-- A station receives an endpoint's attachment, and with it the endpoint's
-- network session key, only when it is approved for the shared network or
-- the endpoint belongs to the station's own tenant. Only a system
-- administrator approves a station, so a station an organization registered
-- itself never receives another organization's keys. Every station, existing
-- or new, starts not approved.
--
-- basestation_sessions.is_network_wide now records whether the session began
-- approved, and a session is resumed only while its station's approval still
-- matches it: a resumed station keeps the attachments it held (BSSCI §3,
-- §5.8), so a session begun approved must not continue unapproved, and one
-- begun unapproved would never receive the other tenants' endpoints.

ALTER TABLE basestations
    ADD COLUMN IF NOT EXISTS is_network_approved BOOLEAN NOT NULL DEFAULT false;

COMMENT ON COLUMN basestations.is_network_approved IS
    'Approved by a system administrator for the shared network: sent the attachments of every tenant, otherwise only its own tenant''s';

COMMENT ON COLUMN basestation_sessions.is_network_wide IS
    'Session begun while its base station was approved for the shared network; resumed only while the approval still matches';
