-- Keep the state that decoding protected payloads carries from one uplink to
-- the next (MIOTY Application Layer Specification 1.1.0, section 3).
--
-- application_session_keys holds, per endpoint, the forward secret
-- application session key its over-the-air attachments have reached (§3.2):
-- each session key derives from the previous one, so only the current key is
-- kept and every new session overwrites it. The key is a keycrypto envelope
-- like every other stored key. app_key_check binds it to the application key
-- the chain started from, so a re-provisioned key starts a new chain.
--
-- application_packet_counters holds, per endpoint and counter_kind, the last
-- packet counter accepted: the application packet counter of the agnosticity
-- modes (§3.5) and the network packet counter of the other protected modes
-- (§3.3); a counter that does not advance is refused. The application
-- counter is never reused while the same application key is used, so
-- key_check binds it to that key and only a re-provisioned key starts a new
-- count. The network counter restarts with each over-the-air attach (radio
-- protocol 1.1.1), so key_check binds it to the application session key:
-- a new session starts a new count, and a pre-attached endpoint, whose
-- session key is its application key, never does. packet_cnt and
-- rx_time identify the telegram that carried it, so its receptions at other
-- base stations are still decoded.
--
-- Both tables reference the endpoint by (tenant_id, endpoint_id), so the
-- database refuses a new row whose tenant is not the endpoint's tenant; the
-- repositories' upserts update a row only under its own tenant.

CREATE UNIQUE INDEX IF NOT EXISTS idx_endpoints_tenant_id_id ON endpoints (tenant_id, id);

CREATE TABLE IF NOT EXISTS application_session_keys (
    endpoint_id BIGINT PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    app_key_check BYTEA NOT NULL CHECK (octet_length(app_key_check) = 32),
    attach_cnt BIGINT NOT NULL CHECK (attach_cnt BETWEEN 0 AND 4294967295),
    session_key BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT fk_application_session_keys_endpoint
        FOREIGN KEY (tenant_id, endpoint_id) REFERENCES endpoints (tenant_id, id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_application_session_keys_tenant ON application_session_keys (tenant_id);

COMMENT ON TABLE application_session_keys IS
    'Current forward secret application session key of an endpoint (AL 1.1.0 §3.2)';
COMMENT ON COLUMN application_session_keys.app_key_check IS
    'HMAC-SHA256 check value of the application key the key chain started from';
COMMENT ON COLUMN application_session_keys.attach_cnt IS
    'Attach counter of the session the key belongs to';
COMMENT ON COLUMN application_session_keys.session_key IS
    'Application session key as a keycrypto envelope';

CREATE TABLE IF NOT EXISTS application_packet_counters (
    endpoint_id BIGINT NOT NULL,
    tenant_id BIGINT NOT NULL,
    counter_kind VARCHAR(32) NOT NULL CHECK (counter_kind IN ('network', 'application')),
    key_check BYTEA NOT NULL CHECK (octet_length(key_check) = 32),
    counter BIGINT NOT NULL CHECK (counter BETWEEN 0 AND 4294967295),
    packet_cnt BIGINT NOT NULL CHECK (packet_cnt BETWEEN 0 AND 4294967295),
    rx_time BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (endpoint_id, counter_kind),
    CONSTRAINT fk_application_packet_counters_endpoint
        FOREIGN KEY (tenant_id, endpoint_id) REFERENCES endpoints (tenant_id, id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_application_packet_counters_tenant ON application_packet_counters (tenant_id);

COMMENT ON TABLE application_packet_counters IS
    'Last packet counter of each kind accepted from an endpoint under the key it counts for (AL 1.1.0 §3.3, §3.5)';
COMMENT ON COLUMN application_packet_counters.counter_kind IS
    'network: the network packet counter of the other protected modes; application: the application packet counter of the agnosticity modes';
COMMENT ON COLUMN application_packet_counters.key_check IS
    'HMAC-SHA256 check value of the key the count belongs to: the application key for the application counter, the application session key for the network counter';
COMMENT ON COLUMN application_packet_counters.counter IS
    'Full 32-bit counter of the last accepted telegram';
COMMENT ON COLUMN application_packet_counters.packet_cnt IS
    'Network packet counter of the telegram that carried it';
COMMENT ON COLUMN application_packet_counters.rx_time IS
    'Radio reception time of that telegram, Unix UTC nanoseconds (BSSCI rxTime)';
