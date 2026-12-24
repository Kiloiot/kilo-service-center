-- The previous release knows no transmission records and keeps its counters in application_packet_counters.
--
-- It cannot keep an endpoint on the new rules, a reading that waits for its decision, an acknowledgment that waits for its command's result, an answer a
-- base station was given for an operation it has not completed, or a used network number above the previous release's own counter;
-- stepping back refuses while any of them exists.

-- guard:begin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM endpoints WHERE rules_status <> 'previous') THEN
        RAISE EXCEPTION 'endpoints are draining or follow the new rules: their packet counters would be lost';
    END IF;
    IF EXISTS (SELECT 1 FROM uplink_transmissions WHERE status = 'open') THEN
        RAISE EXCEPTION 'readings still wait for their decision';
    END IF;
    IF EXISTS (SELECT 1 FROM uplink_transmissions WHERE ack_channels IS NOT NULL) THEN
        RAISE EXCEPTION 'an acknowledgment still waits for the result of its command';
    END IF;
    IF EXISTS (SELECT 1 FROM station_operation_results) THEN
        RAISE EXCEPTION 'a base station operation has not completed: its answer would be lost';
    END IF;
    IF EXISTS (
        SELECT 1
        FROM (SELECT u.endpoint_id, max(u.block_index * 1024 + g.n) AS highest
              FROM used_packet_counters u CROSS JOIN LATERAL generate_series(0, 1023) AS g(n)
              WHERE get_bit(u.bitmap, g.n) = 1
              GROUP BY u.endpoint_id) h
        JOIN application_packet_counters c ON c.endpoint_id = h.endpoint_id AND c.counter_kind = 'network'
        WHERE h.highest > c.counter) THEN
        RAISE EXCEPTION 'used network packet counters exist that the previous counter table does not cover';
    END IF;
END $$;
-- guard:end

DROP TABLE IF EXISTS used_packet_counters;
DROP TABLE IF EXISTS packet_counter_states;
DROP TABLE IF EXISTS station_operation_results;
DROP TABLE IF EXISTS uplink_candidates;
DROP TABLE IF EXISTS uplink_transmissions;
