-- What each base station session has confirmed holding for an endpoint.
--
-- A row says that the station answered the attach or detach propagate of exactly
-- this decision: the attachment decision time, the setup and the session of the
-- endpoint at that moment. A decision, setup or session that differs from the
-- endpoint's present one is not confirmed. Rows are written only from the
-- station's answer, never from what the service center wants the station to hold.
--
-- Whether the service center knows what a session holds is the session's
-- synchronized_at: set when the session is created (it holds nothing) and when a
-- synchronization of a session of unknown state went through every endpoint. A
-- session without it is synchronized as if it might hold any endpoint.

ALTER TABLE basestation_sessions ADD COLUMN IF NOT EXISTS synchronized_at TIMESTAMPTZ;

COMMENT ON COLUMN basestation_sessions.synchronized_at IS
    'When the service center learned what the station holds; NULL while it may hold any endpoint';

-- The endpoint is kept as ep_eui so that a station still holding a removed endpoint can be sent its detach;
-- endpoint_id is cleared when the endpoint is removed.
CREATE TABLE IF NOT EXISTS station_attachments (
    basestation_session_id BIGINT NOT NULL REFERENCES basestation_sessions (id) ON DELETE CASCADE,
    ep_eui BYTEA NOT NULL,
    tenant_id BIGINT NOT NULL,
    endpoint_id BIGINT,
    decision VARCHAR(32) NOT NULL CHECK (decision IN ('attached', 'detached')),
    decided_at TIMESTAMPTZ,
    setup_number BIGINT NOT NULL CHECK (setup_number > 0),
    session_number BIGINT NOT NULL CHECK (session_number >= 0),
    confirmed_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (basestation_session_id, ep_eui),
    CONSTRAINT fk_station_attachments_endpoint
        FOREIGN KEY (tenant_id, endpoint_id) REFERENCES endpoints (tenant_id, id) ON DELETE SET NULL (endpoint_id)
);

CREATE INDEX IF NOT EXISTS idx_station_attachments_endpoint ON station_attachments (tenant_id, endpoint_id);

COMMENT ON TABLE station_attachments IS
    'The attach or detach decision a base station session confirmed for an endpoint';
COMMENT ON COLUMN station_attachments.endpoint_id IS
    'The endpoint the decision was confirmed for; NULL once the endpoint was removed';
COMMENT ON COLUMN station_attachments.decided_at IS
    'Attachment decision time the confirmed propagate carried; NULL for a decision recorded before decisions were timed';
