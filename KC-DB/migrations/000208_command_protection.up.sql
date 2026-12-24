-- State the new rules keep for commands that are protected before they leave
-- for a base station (Application Layer 1.1.0, section 3.3 to 3.6).
--
-- application_key_counters counts the numbers used under one application key.
-- Its key is an HMAC of the endpoint EUI under the application key, so it carries no
-- company data, has no foreign key to endpoints and survives the removal of
-- the endpoint: registering the same key again continues the count. A number
-- is used once, never lowered, and the count never wraps.
--
-- command_sources names who protects the commands of an endpoint under one
-- key: KiloCenter itself or one application center. revision rises when the
-- choice changes.
--
-- downlink_transmissions holds one row per attempt to hand a command to a base
-- station. The exact bytes are stored before the first write, so a resume
-- sends the same bytes and never takes a second number.

-- app_key_changed_at is when the application key was last replaced or removed; what was sent before it
-- was sent under another key. NULL: never since the endpoint was created.
ALTER TABLE endpoints
    ADD COLUMN IF NOT EXISTS app_key_changed_at TIMESTAMPTZ;

ALTER TABLE downlink_queue
    ADD COLUMN IF NOT EXISTS source_type VARCHAR(32) NOT NULL DEFAULT 'kilocenter',
    ADD COLUMN IF NOT EXISTS source_revision BIGINT,
    ADD COLUMN IF NOT EXISTS hold_reason VARCHAR(32);

UPDATE downlink_queue SET source_type = 'application_center' WHERE ac_eui IS NOT NULL;

ALTER TABLE downlink_queue
    ADD CONSTRAINT downlink_queue_source_type_check
        CHECK (source_type IN ('kilocenter', 'application_center')),
    ADD CONSTRAINT downlink_queue_source_revision_check
        CHECK (source_revision IS NULL OR source_revision > 0),
    ADD CONSTRAINT downlink_queue_hold_reason_check
        CHECK (hold_reason IS NULL OR hold_reason IN (
            'draining', 'no_definition', 'unknown_format', 'invalid_mode', 'protection_withheld',
            'source_unverified', 'source_changed', 'counter_unproven', 'needs_new_key', 'key_not_ready',
            'window_not_provable', 'size_exceeded', 'station_unclear', 'counter_bound'));

COMMENT ON COLUMN downlink_queue.source_type IS
    'Who protects the command: kilocenter, or the application center that enqueued it';
COMMENT ON COLUMN downlink_queue.source_revision IS
    'Revision of the endpoint''s command source when the command was queued; NULL under the previous rules';
COMMENT ON COLUMN downlink_queue.hold_reason IS
    'Why a pending command waits; NULL while nothing holds it';

CREATE TABLE IF NOT EXISTS application_key_counters (
    key_fingerprint BYTEA NOT NULL CHECK (octet_length(key_fingerprint) = 32),
    direction VARCHAR(32) NOT NULL CHECK (direction IN ('uplink', 'downlink')),
    last_number BIGINT NOT NULL CHECK (last_number BETWEEN 0 AND 4294967295),
    status VARCHAR(32) NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'unproven', 'exhausted')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (key_fingerprint, direction)
);

COMMENT ON TABLE application_key_counters IS
    'Last application packet counter used under a key; kept when the endpoint is removed';
COMMENT ON COLUMN application_key_counters.key_fingerprint IS
    'HMAC of the endpoint EUI under the application key, independent of the master key';
COMMENT ON COLUMN application_key_counters.last_number IS
    'Last number used; with status open the next one is one higher';
COMMENT ON COLUMN application_key_counters.status IS
    'open, unproven (another source may have used numbers, so the last one is not known), or exhausted (the last number was used)';

CREATE TABLE IF NOT EXISTS command_sources (
    endpoint_id BIGINT NOT NULL,
    tenant_id BIGINT NOT NULL,
    key_fingerprint BYTEA NOT NULL CHECK (octet_length(key_fingerprint) = 32),
    source_type VARCHAR(32) NOT NULL CHECK (source_type IN ('kilocenter', 'application_center')),
    ac_eui BYTEA,
    revision BIGINT NOT NULL CHECK (revision > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (endpoint_id, key_fingerprint),
    CONSTRAINT command_sources_ac_eui_check CHECK (
        (source_type = 'application_center' AND ac_eui IS NOT NULL AND octet_length(ac_eui) = 8)
        OR (source_type = 'kilocenter' AND ac_eui IS NULL)),
    CONSTRAINT fk_command_sources_endpoint
        FOREIGN KEY (tenant_id, endpoint_id) REFERENCES endpoints (tenant_id, id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_command_sources_tenant ON command_sources (tenant_id, endpoint_id);

COMMENT ON TABLE command_sources IS
    'Who protects the commands of an endpoint under one application key';
COMMENT ON COLUMN command_sources.ac_eui IS
    'EUI of the application center; NULL when KiloCenter protects the commands';

CREATE TABLE IF NOT EXISTS downlink_transmissions (
    id BIGSERIAL PRIMARY KEY,
    tenant_id BIGINT NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    downlink_id BIGINT NOT NULL REFERENCES downlink_queue (id) ON DELETE CASCADE,
    attempt INTEGER NOT NULL CHECK (attempt > 0),
    endpoint_id BIGINT NOT NULL,
    setup_number BIGINT NOT NULL CHECK (setup_number > 0),
    session_number BIGINT NOT NULL CHECK (session_number >= 0),
    format INTEGER NOT NULL CHECK (format BETWEEN 0 AND 255),
    crypto_mode SMALLINT NOT NULL CHECK (crypto_mode BETWEEN 0 AND 255),
    key_fingerprint BYTEA CHECK (key_fingerprint IS NULL OR octet_length(key_fingerprint) = 32),
    counter_kind VARCHAR(32) CHECK (counter_kind IN ('network', 'application')),
    counter BIGINT CHECK (counter BETWEEN 0 AND 4294967295),
    source_revision BIGINT CHECK (source_revision IS NULL OR source_revision > 0),
    payload BYTEA NOT NULL CHECK (octet_length(payload) <= 200),
    latest_handover_at TIMESTAMPTZ,
    bs_eui BYTEA CHECK (bs_eui IS NULL OR octet_length(bs_eui) = 8),
    station_operation BIGINT,
    status VARCHAR(32) NOT NULL DEFAULT 'prepared' CHECK (status IN ('prepared', 'handed_over', 'settled', 'burned')),
    station_accepted_at TIMESTAMPTZ,
    radio_sent_at TIMESTAMPTZ,
    endpoint_acknowledged_at TIMESTAMPTZ,
    executed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (downlink_id, attempt),
    CONSTRAINT downlink_transmissions_number_fields_check CHECK (
        (counter_kind IS NULL AND counter IS NULL AND key_fingerprint IS NULL)
        OR (counter_kind IS NOT NULL AND counter IS NOT NULL AND key_fingerprint IS NOT NULL)),
    CONSTRAINT fk_downlink_transmissions_endpoint
        FOREIGN KEY (tenant_id, endpoint_id) REFERENCES endpoints (tenant_id, id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_downlink_transmissions_network_counter
    ON downlink_transmissions (tenant_id, endpoint_id, setup_number, session_number, counter)
    WHERE counter_kind = 'network';
CREATE UNIQUE INDEX IF NOT EXISTS uq_downlink_transmissions_application_counter
    ON downlink_transmissions (key_fingerprint, counter)
    WHERE counter_kind = 'application';
CREATE INDEX IF NOT EXISTS idx_downlink_transmissions_handed_over
    ON downlink_transmissions (downlink_id) WHERE status = 'handed_over';
CREATE INDEX IF NOT EXISTS idx_downlink_transmissions_settled_unacknowledged
    ON downlink_transmissions (updated_at) WHERE status = 'settled' AND endpoint_acknowledged_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_downlink_transmissions_open
    ON downlink_transmissions (tenant_id, endpoint_id) WHERE status IN ('prepared', 'handed_over');

COMMENT ON TABLE downlink_transmissions IS
    'One attempt to hand a command to a base station, with the exact bytes of that attempt';
COMMENT ON COLUMN downlink_transmissions.counter_kind IS
    'network: the packet counter of the uplink that announced the window; application: the key''s own counter; NULL: unprotected data';
COMMENT ON COLUMN downlink_transmissions.latest_handover_at IS
    'Latest moment the bytes can still reach the station in time for the window; NULL for data not tied to one';
COMMENT ON COLUMN downlink_transmissions.status IS
    'prepared (bytes stored), handed_over (written or uncertain), settled (the station gave a final result), burned (never to be sent)';
COMMENT ON COLUMN downlink_transmissions.station_accepted_at IS
    'The station confirmed it holds the command; NULL when not known';
COMMENT ON COLUMN downlink_transmissions.radio_sent_at IS
    'The station reported the radio transmission; NULL when not known';
COMMENT ON COLUMN downlink_transmissions.endpoint_acknowledged_at IS
    'The endpoint acknowledged the reception; NULL when not known';
COMMENT ON COLUMN downlink_transmissions.executed_at IS
    'The endpoint reported the command carried out; NULL when not known';
