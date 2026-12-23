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
-- application_packet_counters holds, per endpoint, the last application
-- packet counter accepted in the agnosticity modes (§3.5); a counter that does
-- not advance is refused. The counter is never reused while the same
-- application key is used, so app_key_check binds it to that key and only a
-- re-provisioned key starts a new count. packet_cnt and rx_time identify the
-- telegram that carried it, so its receptions at other base stations are
-- still decoded.

CREATE TABLE IF NOT EXISTS application_session_keys (
    endpoint_id BIGINT PRIMARY KEY REFERENCES endpoints(id) ON DELETE CASCADE,
    tenant_id BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    app_key_check BYTEA NOT NULL CHECK (octet_length(app_key_check) = 32),
    attach_cnt BIGINT NOT NULL CHECK (attach_cnt BETWEEN 0 AND 4294967295),
    session_key BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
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
    endpoint_id BIGINT PRIMARY KEY REFERENCES endpoints(id) ON DELETE CASCADE,
    tenant_id BIGINT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    app_key_check BYTEA NOT NULL CHECK (octet_length(app_key_check) = 32),
    app_packet_cnt BIGINT NOT NULL CHECK (app_packet_cnt BETWEEN 0 AND 4294967295),
    packet_cnt BIGINT NOT NULL CHECK (packet_cnt BETWEEN 0 AND 4294967295),
    rx_time BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_application_packet_counters_tenant ON application_packet_counters (tenant_id);

COMMENT ON TABLE application_packet_counters IS
    'Last application packet counter accepted from an endpoint in an agnosticity mode (AL 1.1.0 §3.5)';
COMMENT ON COLUMN application_packet_counters.app_key_check IS
    'HMAC-SHA256 check value of the application key the counter was accepted under';
COMMENT ON COLUMN application_packet_counters.app_packet_cnt IS
    'Full 32-bit application packet counter of the last accepted telegram';
COMMENT ON COLUMN application_packet_counters.packet_cnt IS
    'Network packet counter of the telegram that carried it';
COMMENT ON COLUMN application_packet_counters.rx_time IS
    'Radio reception time of that telegram, Unix UTC nanoseconds (BSSCI rxTime)';
