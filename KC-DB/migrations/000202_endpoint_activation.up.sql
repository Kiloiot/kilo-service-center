-- Let one endpoint at a time move from the previous rules to the new ones for
-- keys, attachments, receptions and downlinks.
--
-- setup_number counts the setups of an endpoint: it rises when a key, the EUI
-- or the way the endpoint attaches changes. session_number counts its completed
-- over-the-air attachments; zero means none, and an endpoint attached over the
-- air today starts at one. State recorded for a setup or session never applies
-- to a later one.
--
-- application_key_status outlives the key itself: a forward secret endpoint
-- keeps only the session key its application key led to.
--
-- rules_status is read with every endpoint and changed only under the row lock,
-- which a downlink reservation takes too. endpoint_activations holds what an
-- administrator approved; it is absent under the previous rules.

ALTER TABLE endpoints
    ADD COLUMN IF NOT EXISTS setup_number BIGINT NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS session_number BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS application_key_status VARCHAR(32) NOT NULL DEFAULT 'not_set',
    ADD COLUMN IF NOT EXISTS rules_status VARCHAR(32) NOT NULL DEFAULT 'previous';

ALTER TABLE endpoints
    ADD CONSTRAINT endpoints_setup_number_check CHECK (setup_number > 0),
    ADD CONSTRAINT endpoints_session_number_check CHECK (session_number >= 0),
    ADD CONSTRAINT endpoints_application_key_status_check
        CHECK (application_key_status IN ('not_set', 'ready', 'needs_new_key')),
    ADD CONSTRAINT endpoints_rules_status_check
        CHECK (rules_status IN ('previous', 'draining', 'active'));

UPDATE endpoints SET application_key_status = 'ready' WHERE app_key IS NOT NULL;

UPDATE endpoints e SET session_number = 1
WHERE EXISTS (SELECT 1 FROM endpoint_sessions s WHERE s.endpoint_id = e.id AND s.status = 'active');

COMMENT ON COLUMN endpoints.setup_number IS
    'Rises when a key, the EUI or the way of attaching changes';
COMMENT ON COLUMN endpoints.session_number IS
    'Completed over-the-air attachments; zero before the first one';
COMMENT ON COLUMN endpoints.application_key_status IS
    'not_set, ready, or needs_new_key when the application session key can no longer be reached';
COMMENT ON COLUMN endpoints.rules_status IS
    'previous, draining (approved, no new downlink leaves), or active (the new rules)';

CREATE TABLE IF NOT EXISTS endpoint_activations (
    endpoint_id BIGINT PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    setup_number BIGINT NOT NULL CHECK (setup_number > 0),
    session_number BIGINT NOT NULL CHECK (session_number >= 0),
    corrected_pre_attach BOOLEAN,
    unprotected_policy VARCHAR(32) CHECK (unprotected_policy IN ('deliver', 'withhold')),
    approved_by TEXT NOT NULL,
    approved_at TIMESTAMPTZ NOT NULL,
    activated_at TIMESTAMPTZ,
    CONSTRAINT fk_endpoint_activations_endpoint
        FOREIGN KEY (tenant_id, endpoint_id) REFERENCES endpoints (tenant_id, id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_endpoint_activations_tenant ON endpoint_activations (tenant_id);

COMMENT ON TABLE endpoint_activations IS
    'Approval to move an endpoint to the new rules, valid for exactly this setup and session';
COMMENT ON COLUMN endpoint_activations.corrected_pre_attach IS
    'pre_attach value the activation writes; NULL when the stored one is right';
COMMENT ON COLUMN endpoint_activations.unprotected_policy IS
    'What happens to data without encryption and signature; NULL when the endpoint sends none';
COMMENT ON COLUMN endpoint_activations.activated_at IS
    'When the new rules took effect; NULL while draining';
