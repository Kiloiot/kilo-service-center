-- Cite the current BSSCI sections in the stored comments.

COMMENT ON TABLE basestation_sessions IS
    'Base station sessions, kept to resume a connection (BSSCI §5.3)';
COMMENT ON COLUMN downlink_queue.tx_bs_eui IS
    'EUI of the base station that reported the transmission with dlDataRes (BSSCI §5.14)';
COMMENT ON COLUMN basestations.system_time IS
    'Unix UTC system time from base station, 64 bit, ns resolution (BSSCI §5.5.2)';
COMMENT ON COLUMN basestations.duty_cycle IS
    'Fraction of TX time, sliding window over one hour (BSSCI §5.5.2)';
COMMENT ON COLUMN basestations.uptime_seconds IS
    'System uptime in seconds from base station (BSSCI §5.5.2)';
COMMENT ON COLUMN basestations.temperature_celsius IS
    'System temperature in degree Celsius from base station (BSSCI §5.5.2)';
COMMENT ON COLUMN basestations.cpu_load IS
    'CPU utilization, normalized to 1.0 for all cores (BSSCI §5.5.2)';
COMMENT ON COLUMN basestations.memory_load IS
    'Memory utilization, normalized to 1.0 (BSSCI §5.5.2)';
COMMENT ON COLUMN basestations.bs_config IS
    'Configuration object from base station (BSSCI §5.5.2)';
COMMENT ON COLUMN endpoints.dual_chan IS
    'True if End Point uses dual channel mode (BSSCI §5.8.1)';
COMMENT ON COLUMN endpoints.wide_carr_off IS
    'True if End Point uses wide carrier offset (BSSCI §5.8.1)';
COMMENT ON COLUMN endpoints.long_blk_dist IS
    'True if End Point uses long block distance (BSSCI §5.8.1)';
COMMENT ON COLUMN downlink_queue.priority IS
    'Priority, single precision, higher values are prioritized (BSSCI §5.12.1)';
COMMENT ON COLUMN downlink_queue.user_data IS
    'Queued dlDataQue with its userData, one payload per counter for counter-dependent messages (BSSCI §5.12.1)';
COMMENT ON COLUMN basestation_sessions.encoding IS
    'Message encoding of this session, json or msgpack (BSSCI §3), detected from its first message';
COMMENT ON COLUMN dl_rx_status_queries.op_id IS
    'Service Center operation ID (negative, BSSCI §5.2) of the dlRxStatQry request (BSSCI §5.16.1)';
COMMENT ON COLUMN dl_rx_status_queries.bs_op_id_actual IS
    'Audit field: Base Station operation ID (BSSCI §5.2) of the dlRxStat that answered (BSSCI §5.15.1); not used for correlation, because the two sides number their operations separately';
COMMENT ON COLUMN mioty_message_deduplication.first_rx_time IS
    'Radio reception time (Unix UTC ns, BSSCI §5.10.1 rxTime) of the reception that created the row; the duplicate window is measured from it';
COMMENT ON COLUMN downlink_queue.endpoint_acked_at IS
    'Time an uplink with dlAck acknowledged this transmitted downlink (BSSCI §5.10.1 dlAck, window of packetCnt - 1); NULL until acknowledged';
COMMENT ON COLUMN endpoints.last_detach_packet_cnt IS
    'Packet counter of the last detach (uint32, 0-4294967295) per BSSCI §5.7.1';
COMMENT ON COLUMN endpoints.profile_changed_at IS
    'When an edit last changed the attach propagate parameters (BSSCI §5.8.1); NULL when none has';
