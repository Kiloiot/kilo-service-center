-- Restore the comments of the previous release.

COMMENT ON TABLE basestation_sessions IS
    'Base Station session management per MIOTY BSSCI 3.3 - CRITICAL for connection resumption';
COMMENT ON COLUMN downlink_queue.tx_bs_eui IS
    'EUI of transmitting Base Station per MIOTY BSSCI 3.14.1';
COMMENT ON COLUMN basestations.system_time IS
    'Unix UTC system time from base station, 64 bit, ns resolution per MIOTY BSSCI 3.5.2';
COMMENT ON COLUMN basestations.duty_cycle IS
    'Fraction of TX time, sliding window over one hour per MIOTY BSSCI 3.5.2';
COMMENT ON COLUMN basestations.uptime_seconds IS
    'System uptime in seconds from base station per MIOTY BSSCI 3.5.2';
COMMENT ON COLUMN basestations.temperature_celsius IS
    'System temperature in degree Celsius from base station per MIOTY BSSCI 3.5.2';
COMMENT ON COLUMN basestations.cpu_load IS
    'CPU utilization, normalized to 1.0 for all cores per MIOTY BSSCI 3.5.2';
COMMENT ON COLUMN basestations.memory_load IS
    'Memory utilization, normalized to 1.0 per MIOTY BSSCI 3.5.2';
COMMENT ON COLUMN basestations.bs_config IS
    'Configuration object from base station per MIOTY BSSCI 3.5.2';
COMMENT ON COLUMN endpoints.dual_chan IS
    'True if End Point uses dual channel mode per MIOTY BSSCI v1.0.0 Section 3.8.1';
COMMENT ON COLUMN endpoints.wide_carr_off IS
    'True if End Point uses wide carrier offset per MIOTY BSSCI v1.0.0 Section 3.8.1';
COMMENT ON COLUMN endpoints.long_blk_dist IS
    'True if End Point uses long block distance per MIOTY BSSCI v1.0.0 Section 3.8.1';
COMMENT ON COLUMN downlink_queue.priority IS
    'MIOTY BSSCI §3.12.1: Priority, single precision float (>= 0.0), higher values prioritized';
COMMENT ON COLUMN downlink_queue.user_data IS
    'Canonical MIOTY DLDataQueue with UserData [][]byte for counter-dependent messages (BSSCI §3.12.1)';
COMMENT ON COLUMN basestation_sessions.encoding IS
    'Message encoding for this session (json or msgpack) per BSSCI Section 1 - negotiated on first message';
COMMENT ON COLUMN dl_rx_status_queries.op_id IS
    'Service Center operation ID (negative per BSSCI §2.5) from dlRxStatQry request.';
COMMENT ON COLUMN dl_rx_status_queries.bs_op_id_actual IS
    'Audit field: Actual BS opId from dlRxStat message (positive, BS namespace per BSSCI §2.5). Stored for debugging but not used in correlation WHERE clause. BS opId ≠ SC opId - different namespaces cannot be correlated.';
COMMENT ON COLUMN mioty_message_deduplication.first_rx_time IS
    'Radio reception time (Unix UTC ns, BSSCI §3.10.1 rxTime) of the reception that created the row; the duplicate window is measured from it';
COMMENT ON COLUMN downlink_queue.endpoint_acked_at IS
    'Time an uplink with dlAck acknowledged this transmitted downlink (BSSCI §3.10.1 dlAck, window of packetCnt - 1); NULL until acknowledged';
COMMENT ON COLUMN endpoints.last_detach_packet_cnt IS
    'Packet counter of the last detach (uint32, 0-4294967295) per BSSCI §3.7.1';
COMMENT ON COLUMN endpoints.profile_changed_at IS
    'When an edit last changed the attach propagate parameters (BSSCI §3.8.1); NULL when none has';
