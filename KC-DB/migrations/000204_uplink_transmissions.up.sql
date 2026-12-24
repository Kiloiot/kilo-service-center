-- One reading per radio transmission, however many base stations heard it.
--
-- uplink_transmissions holds one record per transmission: the reading id, the
-- first arrival and the decision time 500 ms later, which later copies never
-- move. uplink_candidates holds every received copy with what is needed to
-- rebuild the decision: exact bytes, check result, decoded values, radio data
-- and flags, and the station operation. Copies with the same content and
-- format are receptions of one candidate; the chosen one has is_winner.
--
-- station_operation_results keeps the answer a base station was given for an
-- operation, so a retry after a lost answer or a restart gets the same one.
-- It goes with its station session and is removed when the operation
-- completes, never by age.
--
-- packet_counter_states holds, per setup and session (network) or per
-- application key (application), the highest accepted number and whether the
-- history before the switch to the new rules is empty, known or unknown.
-- used_packet_counters holds the used network numbers, one row per 1,024
-- numbers as a bitmap.
--
-- A transmission outlives its endpoint: when the endpoint is removed while a
-- reading is collected, the record keeps its owner and the endpoint number and
-- is decided as unresolved. A new registration of the number has another id
-- and never gets it.

CREATE TABLE IF NOT EXISTS uplink_transmissions (
    id BIGSERIAL PRIMARY KEY,
    reading_id UUID NOT NULL,
    tenant_id BIGINT NOT NULL,
    endpoint_id BIGINT,
    ep_eui BYTEA NOT NULL CHECK (octet_length(ep_eui) = 8),
    setup_number BIGINT NOT NULL CHECK (setup_number > 0),
    session_number BIGINT NOT NULL CHECK (session_number >= 0),
    packet_cnt BIGINT NOT NULL CHECK (packet_cnt >= 0),
    first_arrival_at TIMESTAMPTZ NOT NULL,
    decide_at TIMESTAMPTZ NOT NULL,
    status VARCHAR(32) NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'settled', 'unresolved')),
    settled_at TIMESTAMPTZ,
    org_uuid UUID,
    definition_snapshot JSONB,
    calibration JSONB,
    is_accepted BOOLEAN NOT NULL DEFAULT FALSE,
    retry_at TIMESTAMPTZ,
    attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    -- NULL: no acknowledgment waits. Set: the reading acknowledged a command whose result had not arrived; the channels are the ones the acknowledgment is queued on.
    ack_channels message_delivery_channel[],
    CONSTRAINT fk_uplink_transmissions_tenant
        FOREIGN KEY (tenant_id) REFERENCES tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_uplink_transmissions_endpoint
        FOREIGN KEY (tenant_id, endpoint_id) REFERENCES endpoints (tenant_id, id) ON DELETE SET NULL (endpoint_id),
    CONSTRAINT uplink_transmissions_decide_after_arrival CHECK (decide_at >= first_arrival_at),
    CONSTRAINT uplink_transmissions_settled_at CHECK ((status = 'open') = (settled_at IS NULL))
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_uplink_transmissions_reading ON uplink_transmissions (reading_id);
CREATE INDEX IF NOT EXISTS idx_uplink_transmissions_number
    ON uplink_transmissions (tenant_id, endpoint_id, setup_number, session_number, packet_cnt, first_arrival_at DESC);
CREATE INDEX IF NOT EXISTS idx_uplink_transmissions_ack_waiting
    ON uplink_transmissions (tenant_id, ep_eui, packet_cnt) WHERE ack_channels IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_uplink_transmissions_due ON uplink_transmissions (decide_at) WHERE status = 'open';
CREATE INDEX IF NOT EXISTS idx_uplink_transmissions_open_endpoint
    ON uplink_transmissions (tenant_id, endpoint_id, decide_at) WHERE status = 'open';
CREATE INDEX IF NOT EXISTS idx_uplink_transmissions_settled ON uplink_transmissions (settled_at) WHERE status <> 'open';

CREATE TABLE IF NOT EXISTS uplink_candidates (
    id BIGSERIAL PRIMARY KEY,
    transmission_id BIGINT NOT NULL REFERENCES uplink_transmissions (id) ON DELETE CASCADE,
    tenant_id BIGINT NOT NULL,
    content_hash BYTEA NOT NULL CHECK (octet_length(content_hash) = 32),
    format SMALLINT CHECK (format BETWEEN 0 AND 255),
    user_data BYTEA NOT NULL,
    check_status VARCHAR(32) NOT NULL
        CHECK (check_status IN ('valid_signature', 'unsigned', 'invalid_signature', 'unreadable')),
    withheld_reason VARCHAR(64),
    decode_status VARCHAR(32),
    decode_error_code VARCHAR(128),
    decoded_payload JSONB,
    decoded_payload_exact TEXT,
    application_counter BIGINT CHECK (application_counter BETWEEN 0 AND 4294967295),
    application_key_check BYTEA,
    proven_join_id BIGINT REFERENCES pending_joins (id) ON DELETE SET NULL,
    is_winner BOOLEAN NOT NULL DEFAULT FALSE,
    is_own_station BOOLEAN NOT NULL DEFAULT TRUE,
    station_session_id BIGINT REFERENCES basestation_sessions (id) ON DELETE SET NULL,
    bs_eui BYTEA NOT NULL CHECK (octet_length(bs_eui) = 8),
    op_id BIGINT NOT NULL,
    rx_time BIGINT NOT NULL,
    rx_duration BIGINT,
    snr DOUBLE PRECISION NOT NULL,
    rssi DOUBLE PRECISION NOT NULL,
    eq_snr DOUBLE PRECISION,
    profile VARCHAR(20),
    mode VARCHAR(20),
    subpackets JSONB,
    dl_rx_snr DOUBLE PRECISION,
    dl_rx_rssi DOUBLE PRECISION,
    is_dl_open BOOLEAN NOT NULL,
    is_response_exp BOOLEAN NOT NULL,
    is_dl_ack BOOLEAN NOT NULL,
    arrived_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_uplink_candidates_proven_join ON uplink_candidates (proven_join_id) WHERE proven_join_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_uplink_candidates_transmission ON uplink_candidates (tenant_id, transmission_id, arrived_at, id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_uplink_candidates_winner ON uplink_candidates (transmission_id) WHERE is_winner;
CREATE INDEX IF NOT EXISTS idx_uplink_candidates_station_session ON uplink_candidates (station_session_id)
    WHERE station_session_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_uplink_candidates_operation ON uplink_candidates (station_session_id, op_id)
    WHERE station_session_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS station_operation_results (
    station_session_id BIGINT NOT NULL REFERENCES basestation_sessions (id) ON DELETE CASCADE,
    op_id BIGINT NOT NULL,
    tenant_id BIGINT NOT NULL,
    reading_id UUID NOT NULL,
    answered_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (station_session_id, op_id)
);

CREATE TABLE IF NOT EXISTS packet_counter_states (
    tenant_id BIGINT NOT NULL,
    endpoint_id BIGINT NOT NULL,
    counter_kind VARCHAR(32) NOT NULL CHECK (counter_kind IN ('network')),
    setup_number BIGINT NOT NULL CHECK (setup_number >= 0),
    session_number BIGINT NOT NULL CHECK (session_number >= 0),
    key_check BYTEA NOT NULL DEFAULT '\x',
    history_status VARCHAR(32) NOT NULL CHECK (history_status IN ('empty', 'known', 'unknown')),
    highest_counter BIGINT CHECK (highest_counter >= 0),
    floor_counter BIGINT CHECK (floor_counter >= 0),
    signature_checked_at TIMESTAMPTZ,
    valid_signature_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tenant_id, endpoint_id, counter_kind, setup_number, session_number, key_check),
    CONSTRAINT fk_packet_counter_states_endpoint
        FOREIGN KEY (tenant_id, endpoint_id) REFERENCES endpoints (tenant_id, id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS used_packet_counters (
    tenant_id BIGINT NOT NULL,
    endpoint_id BIGINT NOT NULL,
    setup_number BIGINT NOT NULL CHECK (setup_number > 0),
    session_number BIGINT NOT NULL CHECK (session_number >= 0),
    block_index BIGINT NOT NULL CHECK (block_index >= 0),
    bitmap BYTEA NOT NULL CHECK (octet_length(bitmap) = 128),
    PRIMARY KEY (tenant_id, endpoint_id, setup_number, session_number, block_index),
    CONSTRAINT fk_used_packet_counters_endpoint
        FOREIGN KEY (tenant_id, endpoint_id) REFERENCES endpoints (tenant_id, id) ON DELETE CASCADE
);

COMMENT ON COLUMN uplink_transmissions.definition_snapshot IS 'Payload definition as of the first arrival; every copy decodes with it, so later edits count from the next transmission';
COMMENT ON COLUMN uplink_transmissions.calibration IS 'Calibration of the endpoint as of the first arrival';
COMMENT ON COLUMN uplink_transmissions.decide_at IS 'First arrival plus the collection interval; never moved by later copies';
COMMENT ON COLUMN uplink_transmissions.status IS 'open, settled, or unresolved when the owner changed before the decision';
COMMENT ON COLUMN uplink_candidates.content_hash IS 'SHA-256 of the format byte and the exact user data; equal hashes are receptions of one candidate';
COMMENT ON COLUMN uplink_candidates.decoded_payload_exact IS 'Decoded JSON text when it holds a zero character, which jsonb cannot store';
COMMENT ON COLUMN packet_counter_states.floor_counter IS 'Highest number of the history before the switch; numbers up to it are never accepted';
COMMENT ON COLUMN packet_counter_states.signature_checked_at IS 'Last time a signature was checked for this setup, valid or not';
COMMENT ON COLUMN packet_counter_states.valid_signature_at IS 'Last time a valid signature was seen for this setup';
