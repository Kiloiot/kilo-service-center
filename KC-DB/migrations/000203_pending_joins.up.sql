-- A join is reserved for one station before the station answers and completes
-- only when the station confirms it: a reservation that was never completed
-- changes nothing for the endpoint.
--
-- A reservation is for exactly one setup of the endpoint; a later setup change
-- ends it. The session key lives in the row only while the join is reserved.
--
-- session_first_reading_at is when the first reading proved the endpoint's
-- present session; NULL means the endpoint has joined and has not been heard
-- since. Sessions that exist today count as proven.

CREATE TABLE IF NOT EXISTS pending_joins (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    endpoint_id BIGINT NOT NULL,
    setup_number BIGINT NOT NULL CHECK (setup_number > 0),
    attach_cnt BIGINT NOT NULL CHECK (attach_cnt BETWEEN 0 AND 16777215),
    basestation_session_id BIGINT NOT NULL,
    operation_id BIGINT NOT NULL,
    status VARCHAR(32) NOT NULL DEFAULT 'reserved'
        CHECK (status IN ('reserved', 'completed', 'cancelled', 'replaced')),
    session_key BYTEA,
    attach_record JSONB NOT NULL,
    reserved_at TIMESTAMPTZ NOT NULL,
    ended_at TIMESTAMPTZ,
    CONSTRAINT fk_pending_joins_endpoint
        FOREIGN KEY (tenant_id, endpoint_id) REFERENCES endpoints (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT pending_joins_key_only_while_reserved
        CHECK ((status = 'reserved') = (session_key IS NOT NULL)),
    CONSTRAINT pending_joins_end_matches_status
        CHECK ((status = 'reserved') = (ended_at IS NULL))
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_pending_joins_one_reserved
    ON pending_joins (endpoint_id) WHERE status = 'reserved';
CREATE INDEX IF NOT EXISTS idx_pending_joins_tenant_endpoint ON pending_joins (tenant_id, endpoint_id);
CREATE INDEX IF NOT EXISTS idx_pending_joins_ended ON pending_joins (ended_at) WHERE ended_at IS NOT NULL;

COMMENT ON TABLE pending_joins IS
    'A join of an endpoint behind one base station session, from its answer to its completion or end';
COMMENT ON COLUMN pending_joins.session_key IS
    'Session key as a keycrypto envelope; NULL once the join ended';
COMMENT ON COLUMN pending_joins.attach_record IS
    'What the completion writes: the endpoint attach fields and the session parameters';

ALTER TABLE endpoints ADD COLUMN IF NOT EXISTS session_first_reading_at TIMESTAMPTZ;

UPDATE endpoints e SET session_first_reading_at = e.updated_at
WHERE e.session_number > 0;

COMMENT ON COLUMN endpoints.session_first_reading_at IS
    'When the first reading proved the present session; NULL while the endpoint has joined and not been heard since';
