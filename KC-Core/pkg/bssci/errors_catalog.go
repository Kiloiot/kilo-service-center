package bssci

// Error catalog tokens for BSSCI protocol operations
// These tokens enable centralized error messaging and spec traceability
const (
	// Session and connection errors
	errSessionNotFound          = "bssci.error.session_not_found"
	errHandshakeNotComplete     = "bssci.error.handshake_not_complete"
	errSessionNil               = "bssci.error.session_nil"
	errInvalidSessionType       = "bssci.error.invalid_session_type"
	errCannotSendPing           = "bssci.error.cannot_send_ping"
	errBaseStationNotRegistered = "bssci.error.base_station_not_registered"
	errResumeCounterMismatch    = "bssci.error.resume_counter_mismatch"
	errInvalidResumeCounters    = "bssci.error.invalid_resume_counters"
	errSessionResumeUnavailable = "bssci.error.session_resume_unavailable"

	// Protocol/framing errors
	errInvalidMessageFormat  = "bssci.error.invalid_message_format"
	errFailedToEncode        = "bssci.error.failed_to_encode"
	errFailedToMarshal       = "bssci.error.failed_to_marshal"
	errFailedToWritePayload  = "bssci.error.failed_to_write_payload"
	errFailedToDecode        = "bssci.error.failed_to_decode"
	errFailedToDecodePayload = "bssci.error.failed_to_decode_payload"
	errPayloadTooLarge       = "bssci.error.payload_too_large"

	// Version negotiation errors (BSSCI §4.1-4.3)
	errInvalidVersionFormat    = "bssci.error.invalid_version_format"
	errInvalidMajorVersion     = "bssci.error.invalid_major_version"
	errInvalidMinorVersion     = "bssci.error.invalid_minor_version"
	errInvalidPatchVersion     = "bssci.error.invalid_patch_version"
	errUnsupportedMajorVersion = "bssci.error.unsupported_major_version"
	errUnsupportedMinorVersion = "bssci.error.unsupported_minor_version"

	errMandatoryFieldMissing = "bssci.error.mandatory_field_missing"
	errInvalidFieldType      = "bssci.error.invalid_field_type"
	errConditionalRuleFailed = "bssci.error.conditional_rule_failed"

	// Operation ID validation errors (BSSCI §5.2)
	errInvalidOperationID          = "bssci.error.invalid_operation_id"
	errOperationIDNotPositive      = "bssci.error.operation_id_not_positive"
	errOperationIDBackwards        = "bssci.error.operation_id_backwards"
	errOperationIDIncreasing       = "bssci.error.operation_id_increasing"
	errSCOperationIDMustBeNegative = "bssci.error.sc_operation_id_must_be_negative"
	errOperationNotOpen            = "bssci.error.operation_not_open"
	errTooManyOpenOperations       = "bssci.error.too_many_open_operations"
	errTrafficLimited              = "bssci.error.traffic_limited"
	errOperationIDValidation       = "bssci.error.operation_id_validation"
	errInvalidConnectOpId          = "bssci.error.invalid_connect_op_id"
	errConnectOpIDNotZero          = "bssci.error.connect_op_id_not_zero"
	errInvalidConnectCompleteOpId  = "bssci.error.invalid_connect_complete_op_id"

	// Connect operation errors (BSSCI §5.3)
	errMissingBsEui                = "bssci.error.missing_bs_eui"
	errInvalidBsEui                = "bssci.error.invalid_bs_eui"
	errInvalidUUIDByteType         = "bssci.error.invalid_uuid_byte_type"
	errInvalidUUIDLength           = "bssci.error.invalid_uuid_length"
	errUnsupportedUUIDType         = "bssci.error.unsupported_uuid_type"
	errUUIDDataNil                 = "bssci.error.uuid_data_nil"
	errNoConnectedBaseStations     = "bssci.error.no_connected_base_stations"
	errFailedToStartTLS            = "bssci.error.failed_to_start_tls"
	errCommandBeforeHandshake      = "bssci.error.command_before_handshake"
	errInboundServiceCenterCommand = "bssci.error.inbound_service_center_command"
	errInvalidHandshakeState       = "bssci.error.invalid_handshake_state"
	errMissingProtocolVersion      = "bssci.error.missing_protocol_version"
	errMissingBidiFlag             = "bssci.error.missing_bidi_flag"

	// Attach operation errors (BSSCI §5.6)
	errMissingEpEui                 = "bssci.error.missing_ep_eui"
	errAttachOperationFailed        = "bssci.error.attach_operation_failed"
	errAttachPropagateFailed        = "bssci.error.attach_propagate_failed"
	errPropagationBroadcastFailure  = "bssci.error.propagation_broadcast_failure"
	errEndpointAttachFailed         = "bssci.error.endpoint_attach_failed"
	errInvalidEndpointEUIFormat     = "bssci.error.invalid_endpoint_eui_format"
	errBaseStationNotBidirectional  = "bssci.error.base_station_not_bidirectional"
	errNoPendingAttachOperation     = "bssci.error.no_pending_attach_operation"
	errAttachOwnerLookupFailed      = "bssci.error.attach_owner_lookup_failed"
	errPropagateOwnerUnknown        = "bssci.error.propagate_owner_unknown"
	errAttachmentStandingUnknown    = "bssci.error.attachment_standing_unknown"
	errDetachmentStandingUnknown    = "bssci.error.detachment_standing_unknown"
	errPropagateTurnUnavailable     = "bssci.error.propagate_turn_unavailable"
	errOperationSuperseded          = "bssci.error.operation_superseded"
	errNetworkSessionKeyUnavailable = "bssci.error.network_session_key_unavailable"
	errInvalidNwkSnKeyLength        = "bssci.error.invalid_nwk_sn_key_length"
	errBaseStationEUIOutOfRange     = "bssci.error.base_station_eui_out_of_range"

	// UL data transmit errors (BSSCI §5.11)
	errBaseStationTenantMismatch = "bssci.error.base_station_tenant_mismatch"
	errEndpointNotOwned          = "bssci.error.endpoint_not_owned"

	// Detach operation errors (BSSCI §5.7)
	errDetachOperationFailed    = "bssci.error.detach_operation_failed"
	errDetachOwnerLookupFailed  = "bssci.error.detach_owner_lookup_failed"
	errDetachPropagateFailed    = "bssci.error.detach_propagate_failed"
	errEndpointDetachFailed     = "bssci.error.endpoint_detach_failed"
	errNoPendingDetachOperation = "bssci.error.no_pending_detach_operation"
	errDetachSignatureInvalid   = "bssci.error.detach_signature_invalid" // Unknown endpoint signature validation
	errEndpointNotFound         = "bssci.error.endpoint_not_found"       // Endpoint not found during detach validation
	errSignatureMismatch        = "bssci.error.signature_mismatch"

	// Downlink adapter errors (BSSCI §5.13)
	errDLQueueNilResult = "bssci.error.dl_queue_nil_result"

	// Downlink payload size (MIOTY radio protocol §3.6.6.3)
	errDLPayloadTooLarge = "bssci.error.dl_payload_too_large"

	// Downlink data queue errors (BSSCI §5.12)
	errInvalidQueueID                  = "bssci.error.invalid_queue_id"
	errDownlinkMovedDuringRevoke       = "bssci.error.downlink_moved_during_revoke"
	errQueueIDNotFound                 = "bssci.error.queue_id_not_found"
	errMissingQueID                    = "bssci.error.missing_que_id"
	errCannotResolveTenantForQueue     = "bssci.error.cannot_resolve_tenant_for_queue"
	errInvalidPayloadCount             = "bssci.error.invalid_payload_count"
	errCounterDependentPayloadMismatch = "bssci.error.counter_dependent_payload_mismatch"
	errNonCounterDependentMultiPayload = "bssci.error.non_counter_dependent_multi_payload"
	errMissingPacketCnt                = "bssci.error.missing_packet_cnt"
	errMissingResultField              = "bssci.error.missing_result_field"
	errMissingTxTimeOrPacketCnt        = "bssci.error.missing_txtime_or_packetcnt"
	errUnexpectedTxTimeOrPacketCnt     = "bssci.error.unexpected_txtime_or_packetcnt"
	errInvalidTenantIDFormat           = "bssci.error.invalid_tenant_id_format"
	errQueueIDOutOfRange               = "bssci.error.queue_id_out_of_range"
	errNegativeQueueIDInMetadata       = "bssci.error.negative_queue_id_in_metadata"
	errInvalidPacketCounter            = "bssci.error.invalid_packet_counter"

	// DL Data Revoke errors (BSSCI §5.13)
	errCannotSendDlDataRev    = "bssci.error.cannot_send_dl_data_rev"
	errFailedToSendDlDataRev  = "bssci.error.failed_to_send_dl_data_rev"
	errMissingEpEuiInMetadata = "bssci.error.missing_ep_eui_in_metadata"
	errMissingQueIDInMetadata = "bssci.error.missing_que_id_in_metadata"

	// DL RX Status errors (BSSCI §5.15)
	errFailedToPersistDLRXStatus = "bssci.error.failed_to_persist_dl_rx_status"
	errFailedToSendDlRxStatQry   = "bssci.error.failed_to_send_dl_rx_stat_qry"
	errInvalidResultValue        = "bssci.error.invalid_result_value"
	errMissingDlRxEpEui          = "bssci.error.missing_dl_rx_ep_eui"
	errMissingDlRxTime           = "bssci.error.missing_dl_rx_time"
	errMissingDlRxPacketCnt      = "bssci.error.missing_dl_rx_packet_cnt"
	errInvalidDlRxPacketCnt      = "bssci.error.invalid_dl_rx_packet_cnt"
	errMissingDlRxSnr            = "bssci.error.missing_dl_rx_snr"
	errInvalidDlRxSnr            = "bssci.error.invalid_dl_rx_snr"
	errMissingDlRxRssi           = "bssci.error.missing_dl_rx_rssi"
	errInvalidDlRxRssi           = "bssci.error.invalid_dl_rx_rssi"
	errUnexpectedDlRxStatus      = "bssci.error.unexpected_dl_rx_status"

	// Database and persistence errors
	errDatabaseError          = "bssci.error.database_error"
	errDatabaseUpdateFailed   = "bssci.error.database_update_failed"
	errPacketCounterCollision = "bssci.error.packet_counter_collision"

	// Version and protocol compatibility errors
	errVersionIncompatible          = "bssci.error.version_incompatible"
	errSCOperationIDMustNotIncrease = "bssci.error.sc_operation_id_must_not_increase"

	// Propagation and operation failures
	errOperationFailed          = "bssci.error.operation_failed"
	errOperationNotFound        = "bssci.error.operation_not_found"
	errFailedToSendError        = "bssci.error.failed_to_send_error"
	errBaseStationReportedError = "bssci.error.base_station_reported_error"

	// Variable MAC (VM) operation errors
	errVMOperationSentByBS      = "bssci.error.vm_operation_sent_by_bs"
	errMissingRxTime            = "bssci.error.missing_rx_time"
	errFailedToSendVMActivate   = "bssci.error.failed_to_send_vm_activate"
	errFailedToSendVMDeactivate = "bssci.error.failed_to_send_vm_deactivate"
	errFailedToSendVMStatus     = "bssci.error.failed_to_send_vm_status"
	errFailedToSendVMDlData     = "bssci.error.failed_to_send_vm_dl_data"

	// Uplink and telegram field errors (BSSCI §5.6, §5.7, §5.10, §5.11)
	errNwkSnKeyInvalidLength              = "bssci.error.nwk_sn_key_invalid_length"
	errFailedToSendULDataTransmitComplete = "bssci.error.failed_to_send_ul_data_transmit_complete"

	// Session lookup errors (DL RX status query, roaming support)
	errSessionNotReady               = "bssci.error.session_not_ready"
	errSessionNotBidirectional       = "bssci.error.session_not_bidirectional"
	errServingStationLookupFailed    = "bssci.error.serving_station_lookup_failed"
	errFailedToDecryptKey            = "bssci.error.failed_to_decrypt_key"
	errMissingEncryptedKey           = "bssci.error.missing_encrypted_key"
	errFailedToDecodeUserData        = "bssci.error.failed_to_decode_user_data"
	errFailedToSendULTransmit        = "bssci.error.failed_to_send_ul_transmit"
	errMissingAttachCnt              = "bssci.error.missing_attach_cnt"
	errMissingNonce                  = "bssci.error.missing_nonce"
	errMissingSign                   = "bssci.error.missing_sign"
	errInvalidSignature              = "bssci.error.invalid_signature"
	errInvalidAttachCntRange         = "bssci.error.invalid_attach_cnt_range"
	errInvalidNonceElement           = "bssci.error.invalid_nonce_element"
	errInvalidSignElement            = "bssci.error.invalid_sign_element"
	errAttachCounterNotMonotonic     = "bssci.error.attach_counter_not_monotonic"
	errJoinNotAllowed                = "bssci.error.join_not_allowed"
	errJoinInProgress                = "bssci.error.join_in_progress"
	errInvalidSnrValue               = "bssci.error.invalid_snr_value"
	errInvalidRssiValue              = "bssci.error.invalid_rssi_value"
	errInvalidEqSnrValue             = "bssci.error.invalid_eqsnr_value"
	errInvalidSubpackets             = "bssci.error.invalid_subpackets"
	errULUserDataTooLong             = "bssci.error.ul_user_data_too_long"
	errEndpointNotProvisioned        = "bssci.error.endpoint_not_provisioned"
	errRoamingNotAllowed             = "bssci.error.roaming_not_allowed"
	errResponseExpRequiresDlOpen     = "bssci.error.response_exp_requires_dl_open"
	errRxTimeExceedsMaximum          = "bssci.error.rx_time_exceeds_maximum"
	errInvalidRxTimeFormat           = "bssci.error.invalid_rx_time_format"
	errInvalidRxTimeValue            = "bssci.error.invalid_rx_time_value"
	errFailedToPersistULData         = "bssci.error.failed_to_persist_ul_data"
	errFailedToResolveEndpointTenant = "bssci.error.failed_to_resolve_endpoint_tenant"
	errUnsupportedSublayerPrefix     = "bssci.error.unsupported_sublayer_prefix"
	errUnsupportedCommand            = "bssci.error.unsupported_command"

	// Propagate operation errors (BSSCI §5.17 error handling)
	errAttachPropagateRejected = "bssci.error.attach_propagate_rejected"
	errDetachPropagateRejected = "bssci.error.detach_propagate_rejected"

	// Status operation errors
	errFailedToSendStatusRequest             = "bssci.error.failed_to_send_status_request"
	errFailedToPersistPendingStatusOperation = "bssci.error.failed_to_persist_pending_status_operation"

	// SC-initiated operation durability errors (BSSCI §5.2)
	errPendingOpSessionNotPersisted    = "bssci.error.pending_op_session_not_persisted"
	errFailedToPersistPendingOperation = "bssci.error.failed_to_persist_pending_operation"
	errFailedToPersistSessionCounters  = "bssci.error.failed_to_persist_session_counters"
	errFailedToPersistDLRxCorrelation  = "bssci.error.failed_to_persist_dlrx_correlation"
	errMissingStatusCode               = "bssci.error.missing_status_code"
	errMissingStatusMessage            = "bssci.error.missing_status_message"
	errMissingStatusTime               = "bssci.error.missing_status_time"
	errMissingStatusDutyCycle          = "bssci.error.missing_status_duty_cycle"

	// Management HTTP API errors (BSSCI §5.8 attach propagate, §5.9 detach propagate)
	// Exported for use by pkg/management HTTP handlers
	ErrMgmtMethodNotAllowed        = "bssci.mgmt.method_not_allowed"
	ErrMgmtSessionIDRequired       = "bssci.mgmt.session_id_required"
	ErrMgmtInvalidRequestBody      = "bssci.mgmt.invalid_request_body"
	ErrMgmtInvalidNwkSnKeyEncoding = "bssci.mgmt.invalid_nwk_sn_key_encoding"
	ErrMgmtInvalidNwkSnKeyLength   = "bssci.mgmt.invalid_nwk_sn_key_length"
	ErrMgmtAttachPropagateFailed   = "bssci.mgmt.attach_propagate_failed"
	ErrMgmtDetachPropagateFailed   = "bssci.mgmt.detach_propagate_failed"
	ErrMgmtJSONEncodeFailed        = "bssci.mgmt.json_encode_failed"
	ErrMgmtFailedToBindAddress     = "bssci.mgmt.failed_to_bind_address"
	ErrMgmtServerFailed            = "bssci.mgmt.server_failed"

	// Type conversion and validation errors
	errInvalidFieldValue = "bssci.error.invalid_field_value"

	// Float validation errors (BSSCI §5.15.1)
	errInvalidFloatNaN = "bssci.err.invalid_float_nan"
	errInvalidFloatInf = "bssci.err.invalid_float_inf"
	errFloatOutOfRange = "bssci.err.float_out_of_range"

	// Outbound message validation errors (BSSCI §4.5)
	errOutboundMissingCommand        = "bssci.error.outbound_missing_command"
	errOutboundMissingField          = "bssci.error.outbound_missing_field"
	errOutboundMissingMandatoryField = "bssci.error.outbound_missing_mandatory_field"
	errOutboundExtraField            = "bssci.error.outbound_extra_field"
	errOutboundUnknownCommand        = "bssci.error.outbound_unknown_command"
	errOutboundMarshalFailed         = "bssci.error.outbound_marshal_failed"
	errOutboundInvalidFieldType      = "bssci.error.outbound_invalid_field_type"
)

// Catalog tokens emitted or matched outside this package: the service-layer
// emitters and the gRPC status mapping.
const (
	// Version negotiation errors (used by SessionService)
	ErrUnsupportedMajorVersion = errUnsupportedMajorVersion
	ErrUnsupportedMinorVersion = errUnsupportedMinorVersion

	// Connection errors (used by ConnectionService)
	ErrBaseStationNotRegistered = errBaseStationNotRegistered

	// Operation errors (used by StatusService)
	ErrOperationNotFound = errOperationNotFound

	// Session/ping tokens matched by the gRPC layer when mapping catalog
	// errors to status codes.
	ErrTokenSessionNotFound = errSessionNotFound
	ErrTokenCannotSendPing  = errCannotSendPing

	// Downlink errors (used by DownlinkService)
	ErrDLQueueNilResult            = errDLQueueNilResult
	ErrInvalidQueueID              = errInvalidQueueID              // BSSCI §5.13 revoke validation
	ErrCannotResolveTenantForQueue = errCannotResolveTenantForQueue // BSSCI §5.13 tenant routing
	ErrDatabaseUpdateFailed        = errDatabaseUpdateFailed        // BSSCI §5.13 persistence errors
	ErrQueueIDOutOfRange           = errQueueIDOutOfRange           // BSSCI §5.14 dlDataRes queue id range
	ErrInvalidTenantIDFormat       = errInvalidTenantIDFormat       // BSSCI §5.14 dlDataRes tenant routing
	ErrQueueIDNotFound             = errQueueIDNotFound             // BSSCI §5.14 dlDataRes unknown queue id

	// DL RX status validation errors (BSSCI §5.15.1)

	// Propagation broadcast errors (used by propagation service)
	ErrPropagationBroadcastFailure = errPropagationBroadcastFailure

	// Uplink classifier refusals (used by the uplink ingest service)
	ErrTokenPacketCounterCollision = errPacketCounterCollision
)

// ErrorDefinition maps error tokens to messages, spec sections, and severity
// This enables spec traceability and structured error reporting for BSSCI v1.0.0
type ErrorDefinition struct {
	Token       string // Error token (e.g., "bssci.error.session_not_found")
	Message     string // Human-readable message
	SpecSection string // BSSCI spec reference (e.g., "§5.3", "§5.6.1")
	Severity    string // "error", "warning", "protocol_violation"
}

// errorDefinitions maps error tokens to full metadata
var errorDefinitions = map[string]ErrorDefinition{
	// Session and connection errors
	errSessionNotFound: {
		Token:       "bssci.error.session_not_found",
		Message:     "Session not found",
		SpecSection: "§5.3",
		Severity:    SeverityError,
	},
	errHandshakeNotComplete: {
		Token:       "bssci.error.handshake_not_complete",
		Message:     "Handshake not complete",
		SpecSection: "§5.3.3",
		Severity:    "protocol_violation",
	},
	errSessionNil: {
		Token:       "bssci.error.session_nil",
		Message:     "Invalid session: session is nil",
		SpecSection: "§5.3",
		Severity:    SeverityError,
	},
	errInvalidSessionType: {
		Token:       "bssci.error.invalid_session_type",
		Message:     "Invalid session type or nil session",
		SpecSection: "§5.3",
		Severity:    SeverityError,
	},
	errCannotSendPing: {
		Token:       "bssci.error.cannot_send_ping",
		Message:     "Cannot send ping: handshake not complete",
		SpecSection: "§5.4",
		Severity:    "protocol_violation",
	},
	errBaseStationTenantMismatch: {
		Token:       "bssci.error.base_station_tenant_mismatch",
		Message:     "Base station belongs to another tenant",
		SpecSection: "§5.11",
		Severity:    SeverityError,
	},
	errEndpointNotOwned: {
		Token:       "bssci.error.endpoint_not_owned",
		Message:     "Endpoint is not owned by the requesting tenant",
		SpecSection: "§5.11",
		Severity:    SeverityError,
	},
	errBaseStationNotRegistered: {
		Token:       "bssci.error.base_station_not_registered",
		Message:     "Base station not registered",
		SpecSection: "§5.3",
		Severity:    SeverityError,
	},
	errSessionResumeUnavailable: {
		Token:       "bssci.error.session_resume_unavailable",
		Message:     "Session resume temporarily unavailable; retry",
		SpecSection: "§5.3",
		Severity:    SeverityError,
	},
	errResumeCounterMismatch: {
		Token:       "bssci.error.resume_counter_mismatch",
		Message:     "Resume rejected: operation counters do not match persisted session state",
		SpecSection: "§5.2",
		Severity:    "protocol_violation",
	},
	errInvalidResumeCounters: {
		Token:       "bssci.error.invalid_resume_counters",
		Message:     "Resume counters invalid: mutual presence or sign constraints violated",
		SpecSection: "§5.3.1",
		Severity:    "protocol_violation",
	},

	// Protocol/framing errors
	errInvalidMessageFormat: {
		Token:       "bssci.error.invalid_message_format",
		Message:     "Invalid message format",
		SpecSection: "§5.1",
		Severity:    "protocol_violation",
	},
	errFailedToEncode: {
		Token:       "bssci.error.failed_to_encode",
		Message:     "Failed to encode message",
		SpecSection: "§5.1",
		Severity:    SeverityError,
	},
	errFailedToMarshal: {
		Token:       "bssci.error.failed_to_marshal",
		Message:     "Failed to marshal message",
		SpecSection: "§5.1",
		Severity:    SeverityError,
	},
	errFailedToWritePayload: {
		Token:       "bssci.error.failed_to_write_payload",
		Message:     "Failed to write payload",
		SpecSection: "§5.1",
		Severity:    SeverityError,
	},
	errFailedToDecode: {
		Token:       "bssci.error.failed_to_decode",
		Message:     "Failed to decode",
		SpecSection: "§5.1",
		Severity:    SeverityError,
	},
	errFailedToDecodePayload: {
		Token:       "bssci.error.failed_to_decode_payload",
		Message:     "Failed to decode payload",
		SpecSection: "§5.1",
		Severity:    SeverityError,
	},
	errPayloadTooLarge: {
		Token:       "bssci.error.payload_too_large",
		Message:     "Payload exceeds maximum size (4GB for uint32 length field)",
		SpecSection: "§5.1",
		Severity:    SeverityError,
	},

	// Version negotiation errors (BSSCI §4.1-4.3)
	errInvalidVersionFormat: {
		Token:       "bssci.error.invalid_version_format",
		Message:     "Invalid version format",
		SpecSection: "§4",
		Severity:    "protocol_violation",
	},
	errInvalidMajorVersion: {
		Token:       "bssci.error.invalid_major_version",
		Message:     "Invalid major version",
		SpecSection: "§4.1",
		Severity:    "protocol_violation",
	},
	errInvalidMinorVersion: {
		Token:       "bssci.error.invalid_minor_version",
		Message:     "Invalid minor version",
		SpecSection: "§4.2",
		Severity:    "protocol_violation",
	},
	errInvalidPatchVersion: {
		Token:       "bssci.error.invalid_patch_version",
		Message:     "Invalid patch version",
		SpecSection: "§4.3",
		Severity:    "protocol_violation",
	},
	errUnsupportedMajorVersion: {
		Token:       "bssci.error.unsupported_major_version",
		Message:     "Unsupported major version",
		SpecSection: "§4.1",
		Severity:    "protocol_violation",
	},
	errUnsupportedMinorVersion: {
		Token:       "bssci.error.unsupported_minor_version",
		Message:     "Unsupported minor version",
		SpecSection: "§4.2",
		Severity:    "protocol_violation",
	},

	// Message normalization errors (BSSCI §4.4)
	errMandatoryFieldMissing: {
		Token:       "bssci.error.mandatory_field_missing",
		Message:     "Mandatory field missing",
		SpecSection: "§4.4",
		Severity:    "protocol_violation",
	},
	errInvalidFieldType: {
		Token:       "bssci.error.invalid_field_type",
		Message:     "Invalid field type",
		SpecSection: "§4.4",
		Severity:    "protocol_violation",
	},
	errConditionalRuleFailed: {
		Token:       "bssci.error.conditional_rule_failed",
		Message:     "Conditional field requirement failed",
		SpecSection: "§4.4",
		Severity:    "protocol_violation",
	},

	// Operation ID validation errors (BSSCI §5.2)
	errInvalidOperationID: {
		Token:       "bssci.error.invalid_operation_id",
		Message:     "Invalid operation ID",
		SpecSection: "§5.2",
		Severity:    "protocol_violation",
	},
	errOperationIDNotPositive: {
		Token:       "bssci.error.operation_id_not_positive",
		Message:     "Base station operation ID must be positive",
		SpecSection: "§5.2",
		Severity:    "protocol_violation",
	},
	errOperationIDBackwards: {
		Token:       "bssci.error.operation_id_backwards",
		Message:     "Base station operation ID must not go backwards",
		SpecSection: "§5.2",
		Severity:    "protocol_violation",
	},
	errOperationNotOpen: {
		Token:       "bssci.error.operation_not_open",
		Message:     "Base station operation ID does not name an open operation",
		SpecSection: "§5.2",
		Severity:    "protocol_violation",
	},
	errTrafficLimited: {
		Token:       "bssci.error.traffic_limited",
		Message:     "Base station sends faster than its traffic budget allows; retry later",
		SpecSection: "§5.17",
		Severity:    "warning",
	},
	errTooManyOpenOperations: {
		Token:       "bssci.error.too_many_open_operations",
		Message:     "Base station holds too many open operations on this connection",
		SpecSection: "§5.2",
		Severity:    "protocol_violation",
	},
	errSCOperationIDMustBeNegative: {
		Token:       "bssci.error.sc_operation_id_must_be_negative",
		Message:     "Service Center operation ID must be negative",
		SpecSection: "§5.2-02",
		Severity:    "protocol_violation",
	},
	errOperationIDValidation: {
		Token:       "bssci.error.operation_id_validation",
		Message:     "Operation ID validation failed",
		SpecSection: "§5.2",
		Severity:    "protocol_violation",
	},
	errInvalidConnectOpId: {
		Token:       "bssci.error.invalid_connect_op_id",
		Message:     "Invalid connect opId",
		SpecSection: "§5.3.1",
		Severity:    "protocol_violation",
	},
	errConnectOpIDNotZero: {
		Token:       "bssci.error.connect_op_id_not_zero",
		Message:     "Connect operation must use opId 0",
		SpecSection: "§5.3.1",
		Severity:    "protocol_violation",
	},
	errInvalidConnectCompleteOpId: {
		Token:       "bssci.error.invalid_connect_complete_op_id",
		Message:     "Invalid opId for connect complete",
		SpecSection: "§5.3.3",
		Severity:    "protocol_violation",
	},

	// Connect operation errors (BSSCI §5.3)
	errMissingBsEui: {
		Token:       "bssci.error.missing_bs_eui",
		Message:     "Missing bsEui",
		SpecSection: "§5.3.1",
		Severity:    SeverityError,
	},
	errInvalidBsEui: {
		Token:       "bssci.error.invalid_bs_eui",
		Message:     "Invalid bsEui: negative value not allowed",
		SpecSection: "§5.3.1",
		Severity:    SeverityError,
	},
	errInvalidUUIDByteType: {
		Token:       "bssci.error.invalid_uuid_byte_type",
		Message:     "Invalid UUID byte type",
		SpecSection: "§5.3.1",
		Severity:    SeverityError,
	},
	errInvalidUUIDLength: {
		Token:       "bssci.error.invalid_uuid_length",
		Message:     "UUID must be 16 bytes",
		SpecSection: "§5.3.1",
		Severity:    SeverityError,
	},
	errUnsupportedUUIDType: {
		Token:       "bssci.error.unsupported_uuid_type",
		Message:     "Unsupported UUID type",
		SpecSection: "§5.3.1",
		Severity:    SeverityError,
	},
	errNoConnectedBaseStations: {
		Token:       "bssci.error.no_connected_base_stations",
		Message:     "No connected base stations available",
		SpecSection: "§5.3",
		Severity:    SeverityError,
	},
	errFailedToStartTLS: {
		Token:       "bssci.error.failed_to_start_tls",
		Message:     "Failed to start TLS listener",
		SpecSection: "§3",
		Severity:    SeverityError,
	},
	errCommandBeforeHandshake: {
		Token:       "bssci.error.command_before_handshake",
		Message:     "Operation not allowed before connect handshake completes",
		SpecSection: "§5.3",
		Severity:    "protocol_violation",
	},
	errInboundServiceCenterCommand: {
		Token:       "bssci.error.inbound_service_center_command",
		Message:     "Inbound service-center-initiated command is not permitted",
		SpecSection: "§5.5",
		Severity:    SeverityError,
	},
	errInvalidHandshakeState: {
		Token:       "bssci.error.invalid_handshake_state",
		Message:     "Connect operation message not valid in current handshake state",
		SpecSection: "§5.3",
		Severity:    "protocol_violation",
	},
	errMissingProtocolVersion: {
		Token:       "bssci.error.missing_protocol_version",
		Message:     "Protocol version must be provided by Base Station",
		SpecSection: "§5.3",
		Severity:    SeverityError,
	},
	errMissingBidiFlag: {
		Token:       "bssci.error.missing_bidi_flag",
		Message:     "Bidirectional capability flag (bidi) must be explicitly declared",
		SpecSection: "§5.3",
		Severity:    SeverityError,
	},

	// Attach operation errors (BSSCI §5.6)
	errMissingEpEui: {
		Token:       "bssci.error.missing_ep_eui",
		Message:     "Missing epEui",
		SpecSection: "§5.6.1, §5.7.1, §5.10.1",
		Severity:    SeverityError,
	},
	errAttachOperationFailed: {
		Token:       "bssci.error.attach_operation_failed",
		Message:     "Attach operation failed",
		SpecSection: "§5.6",
		Severity:    SeverityError,
	},
	errAttachPropagateFailed: {
		Token:       "bssci.error.attach_propagate_failed",
		Message:     "Attach propagate failed",
		SpecSection: "§5.8",
		Severity:    SeverityError,
	},
	errPropagationBroadcastFailure: {
		Token:       "bssci.error.propagation_broadcast_failure",
		Message:     "Propagation broadcast encountered failures",
		SpecSection: "§5.8.3",
		Severity:    SeverityError,
	},
	errEndpointAttachFailed: {
		Token:       "bssci.error.endpoint_attach_failed",
		Message:     "Endpoint attach failed",
		SpecSection: "§5.6",
		Severity:    SeverityError,
	},
	errInvalidEndpointEUIFormat: {
		Token:       "bssci.error.invalid_endpoint_eui_format",
		Message:     "Invalid endpoint EUI format",
		SpecSection: "§5.6.1",
		Severity:    SeverityError,
	},
	errBaseStationNotBidirectional: {
		Token:       "bssci.error.base_station_not_bidirectional",
		Message:     "Base station not bidirectional",
		SpecSection: "§5.11",
		Severity:    SeverityError,
	},
	errNoPendingAttachOperation: {
		Token:       "bssci.error.no_pending_attach_operation",
		Message:     "No pending attach operation",
		SpecSection: "§5.6",
		Severity:    SeverityError,
	},
	errAttachOwnerLookupFailed: {
		Token:       "bssci.error.attach_owner_lookup_failed",
		Message:     "Attach owner lookup failed",
		SpecSection: "§5.6",
		Severity:    SeverityError,
	},
	errPropagateOwnerUnknown: {
		Token:       "bssci.error.propagate_owner_unknown",
		Message:     "Attach propagate names no endpoint owner",
		SpecSection: "§5.8",
		Severity:    SeverityError,
	},
	errAttachmentStandingUnknown: {
		Token:       "bssci.error.attachment_standing_unknown",
		Message:     "Could not check that the propagated attachment still stands",
		SpecSection: "§5.8",
		Severity:    SeverityError,
	},
	errDetachmentStandingUnknown: {
		Token:       "bssci.error.detachment_standing_unknown",
		Message:     "Could not check that the propagated detachment still stands",
		SpecSection: "§5.9",
		Severity:    SeverityError,
	},
	errOperationSuperseded: {
		Token:       "bssci.error.operation_superseded",
		Message:     "The stored operation no longer stands",
		SpecSection: "§5.8, §5.9",
		Severity:    SeverityError,
	},
	errPropagateTurnUnavailable: {
		Token:       "bssci.error.propagate_turn_unavailable",
		Message:     "Base station did not take the propagate before its deadline",
		SpecSection: "§5.8, §5.9",
		Severity:    SeverityError,
	},
	errNetworkSessionKeyUnavailable: {
		Token:       "bssci.error.network_session_key_unavailable",
		Message:     "Endpoint network session key unavailable",
		SpecSection: "§5.8",
		Severity:    SeverityError,
	},
	errInvalidNwkSnKeyLength: {
		Token:       "bssci.error.invalid_nwk_sn_key_length",
		Message:     "Network session key must be exactly 16 bytes",
		SpecSection: "§5.8.1",
		Severity:    SeverityError,
	},
	errBaseStationEUIOutOfRange: {
		Token:       "bssci.error.base_station_eui_out_of_range",
		Message:     "Base station EUI exceeds signed 64-bit integer range",
		SpecSection: "§5.3.1 (bsEui), §5.6.1 (attach telemetry)",
		Severity:    "protocol_violation",
	},

	// Detach operation errors (BSSCI §5.7)
	errDetachOperationFailed: {
		Token:       "bssci.error.detach_operation_failed",
		Message:     "Detach operation failed",
		SpecSection: "§5.7",
		Severity:    SeverityError,
	},
	errDetachOwnerLookupFailed: {
		Token:       "bssci.error.detach_owner_lookup_failed",
		Message:     "Detach owner lookup failed",
		SpecSection: "§5.7",
		Severity:    SeverityError,
	},
	errDetachPropagateFailed: {
		Token:       "bssci.error.detach_propagate_failed",
		Message:     "Detach propagate failed",
		SpecSection: "§5.9",
		Severity:    SeverityError,
	},
	errAttachPropagateRejected: {
		Token:       "bssci.error.attach_propagate_rejected",
		Message:     "Base station rejected attach propagate operation",
		SpecSection: "§5.17",
		Severity:    SeverityError,
	},
	errDetachPropagateRejected: {
		Token:       "bssci.error.detach_propagate_rejected",
		Message:     "Base station rejected detach propagate operation",
		SpecSection: "§5.17",
		Severity:    SeverityError,
	},
	errEndpointDetachFailed: {
		Token:       "bssci.error.endpoint_detach_failed",
		Message:     "Endpoint detach failed",
		SpecSection: "§5.7",
		Severity:    SeverityError,
	},
	errNoPendingDetachOperation: {
		Token:       "bssci.error.no_pending_detach_operation",
		Message:     "No pending detach operation",
		SpecSection: "§5.7",
		Severity:    SeverityError,
	},
	errDetachSignatureInvalid: {
		Token:       "bssci.error.detach_signature_invalid",
		Message:     "Unknown endpoint detach signature validation failed",
		SpecSection: "§5.7",
		Severity:    SeverityError,
	},
	errEndpointNotFound: {
		Token:       "bssci.error.endpoint_not_found",
		Message:     "Unknown endpoint not found in database",
		SpecSection: "§5.7",
		Severity:    SeverityError,
	},
	errSignatureMismatch: {
		Token:       "bssci.error.signature_mismatch",
		Message:     "Cryptographic signature verification failed",
		SpecSection: "§5.7.1",
		Severity:    SeverityError,
	},

	// Downlink adapter errors (BSSCI §5.13)
	errDLQueueNilResult: {
		Token:       "bssci.error.dl_queue_nil_result",
		Message:     "QueueDownlinkInternal returned nil result",
		SpecSection: "§5.13",
		Severity:    SeverityError,
	},

	// Downlink payload size (MIOTY radio protocol §3.6.6.3)
	errDLPayloadTooLarge: {
		Token:       "bssci.error.dl_payload_too_large",
		Message:     "Downlink payload exceeds 200-byte maximum (MIOTY radio protocol §3.6.6.3)",
		SpecSection: "radio protocol §3.6.6.3",
		Severity:    SeverityError,
	},

	// Downlink data queue errors (BSSCI §5.12)
	errInvalidQueueID: {
		Token:       "bssci.error.invalid_queue_id",
		Message:     "Invalid queue ID",
		SpecSection: "§5.13",
		Severity:    SeverityError,
	},
	errDownlinkMovedDuringRevoke: {
		Token:       "bssci.error.downlink_moved_during_revoke",
		Message:     "Downlink moved to another base station while it was being revoked",
		SpecSection: "§5.13",
		Severity:    SeverityError,
	},
	errQueueIDNotFound: {
		Token:       "bssci.error.queue_id_not_found",
		Message:     "Queue ID not found",
		SpecSection: "§5.14",
		Severity:    SeverityError,
	},
	errMissingQueID: {
		Token:       "bssci.error.missing_que_id",
		Message:     "Missing queId",
		SpecSection: "§5.12.1",
		Severity:    SeverityError,
	},
	errCannotResolveTenantForQueue: {
		Token:       "bssci.error.cannot_resolve_tenant_for_queue",
		Message:     "Cannot resolve tenant for queue",
		SpecSection: "§5.13",
		Severity:    SeverityError,
	},
	errInvalidPayloadCount: {
		Token:       "bssci.error.invalid_payload_count",
		Message:     "Invalid payload count",
		SpecSection: "§5.12.1",
		Severity:    SeverityError,
	},
	errCounterDependentPayloadMismatch: {
		Token:       "bssci.error.counter_dependent_payload_mismatch",
		Message:     "Counter-dependent mode payload mismatch",
		SpecSection: "§5.12.1",
		Severity:    SeverityError,
	},
	errNonCounterDependentMultiPayload: {
		Token:       "bssci.error.non_counter_dependent_multi_payload",
		Message:     "Non-counter-dependent mode requires exactly 1 payload",
		SpecSection: "§5.12.1",
		Severity:    SeverityError,
	},
	errMissingPacketCnt: {
		Token:       "bssci.error.missing_packet_cnt",
		Message:     "Missing packetCnt",
		SpecSection: "§5.7.1, §5.10.1",
		Severity:    SeverityError,
	},
	errMissingResultField: {
		Token:       "bssci.error.missing_result_field",
		Message:     "Missing result field in dlDataRes",
		SpecSection: "§5.14.1",
		Severity:    "protocol_violation",
	},
	errMissingTxTimeOrPacketCnt: {
		Token:       "bssci.error.missing_txtime_or_packetcnt",
		Message:     "txTime and packetCnt are required when result='sent'",
		SpecSection: "§5.14.1",
		Severity:    "protocol_violation",
	},
	errUnexpectedTxTimeOrPacketCnt: {
		Token:       "bssci.error.unexpected_txtime_or_packetcnt",
		Message:     "txTime and packetCnt must not be present when result is not 'sent'",
		SpecSection: "§5.14.1",
		Severity:    "protocol_violation",
	},
	errInvalidTenantIDFormat: {
		Token:       "bssci.error.invalid_tenant_id_format",
		Message:     "Invalid tenant ID format",
		SpecSection: "§5.14",
		Severity:    SeverityError,
	},
	errQueueIDOutOfRange: {
		Token:       "bssci.error.queue_id_out_of_range",
		Message:     "Queue ID exceeds maximum safe value for int64 conversion",
		SpecSection: "§5.14",
		Severity:    SeverityError,
	},
	errNegativeQueueIDInMetadata: {
		Token:       "bssci.error.negative_queue_id_in_metadata",
		Message:     "Negative queue ID found in operation metadata",
		SpecSection: "§5.13",
		Severity:    SeverityError,
	},
	errInvalidPacketCounter: {
		Token:       "bssci.error.invalid_packet_counter",
		Message:     "Packet counter value must be in uint32 range (0 to 4294967295)",
		SpecSection: "§5.12.1",
		Severity:    "protocol_violation",
	},

	// DL Data Revoke errors (BSSCI §5.13)
	errCannotSendDlDataRev: {
		Token:       "bssci.error.cannot_send_dl_data_rev",
		Message:     "Cannot send dlDataRev: handshake not complete",
		SpecSection: "§5.13",
		Severity:    "protocol_violation",
	},
	errFailedToSendDlDataRev: {
		Token:       "bssci.error.failed_to_send_dl_data_rev",
		Message:     "Failed to send dlDataRev",
		SpecSection: "§5.13",
		Severity:    SeverityError,
	},
	errMissingEpEuiInMetadata: {
		Token:       "bssci.error.missing_ep_eui_in_metadata",
		Message:     "Missing epEui in metadata",
		SpecSection: "§5.13",
		Severity:    SeverityError,
	},
	errMissingQueIDInMetadata: {
		Token:       "bssci.error.missing_que_id_in_metadata",
		Message:     "Missing queId in metadata",
		SpecSection: "§5.13",
		Severity:    SeverityError,
	},

	// DL RX Status errors (BSSCI §5.15)
	errFailedToPersistDLRXStatus: {
		Token:       "bssci.error.failed_to_persist_dl_rx_status",
		Message:     "Failed to persist DL RX status",
		SpecSection: "§5.15",
		Severity:    SeverityError,
	},
	errFailedToSendDlRxStatQry: {
		Token:       "bssci.error.failed_to_send_dl_rx_stat_qry",
		Message:     "Failed to send dlRxStatQry",
		SpecSection: "§5.16",
		Severity:    SeverityError,
	},
	errInvalidResultValue: {
		Token:       "bssci.error.invalid_result_value",
		Message:     "Invalid result value",
		SpecSection: "§5.14.1",
		Severity:    SeverityError,
	},
	errMissingDlRxEpEui: {
		Token:       "bssci.error.missing_dl_rx_ep_eui",
		Message:     "Missing epEui in dlRxStat",
		SpecSection: "§5.15.1",
		Severity:    "protocol_violation",
	},
	errMissingDlRxTime: {
		Token:       "bssci.error.missing_dl_rx_time",
		Message:     "Missing rxTime in dlRxStat",
		SpecSection: "§5.15.1",
		Severity:    "protocol_violation",
	},
	errMissingDlRxPacketCnt: {
		Token:       "bssci.error.missing_dl_rx_packet_cnt",
		Message:     "Missing packetCnt in dlRxStat",
		SpecSection: "§5.15.1",
		Severity:    "protocol_violation",
	},
	errInvalidDlRxPacketCnt: {
		Token:       "bssci.error.invalid_dl_rx_packet_cnt",
		Message:     "Invalid packetCnt in dlRxStat",
		SpecSection: "§5.15.1",
		Severity:    "protocol_violation",
	},
	errMissingDlRxSnr: {
		Token:       "bssci.error.missing_dl_rx_snr",
		Message:     "Missing dlRxSnr in dlRxStat",
		SpecSection: "§5.15.1",
		Severity:    "protocol_violation",
	},
	errInvalidDlRxSnr: {
		Token:       "bssci.error.invalid_dl_rx_snr",
		Message:     "dlRxSnr value must be in uint32 range (0 to 4294967295)",
		SpecSection: "§5.15.1",
		Severity:    "protocol_violation",
	},
	errMissingDlRxRssi: {
		Token:       "bssci.error.missing_dl_rx_rssi",
		Message:     "Missing dlRxRssi in dlRxStat",
		SpecSection: "§5.15.1",
		Severity:    "protocol_violation",
	},
	errInvalidDlRxRssi: {
		Token:       "bssci.error.invalid_dl_rx_rssi",
		Message:     "dlRxRssi value must be in uint32 range (0 to 4294967295)",
		SpecSection: "§5.15.1",
		Severity:    "protocol_violation",
	},
	errUnexpectedDlRxStatus: {
		Token:       "bssci.error.unexpected_dl_rx_status",
		Message:     "Received dlRxStat with no pending query",
		SpecSection: "§5.15",
		Severity:    "protocol_violation",
	},

	// Database and persistence errors
	errDatabaseError: {
		Token:       "bssci.error.database_error",
		Message:     "Database error",
		SpecSection: "§5.17",
		Severity:    SeverityError,
	},
	errDatabaseUpdateFailed: {
		Token:       "bssci.error.database_update_failed",
		Message:     "Database update failed",
		SpecSection: "§5.13",
		Severity:    SeverityError,
	},
	errPacketCounterCollision: {
		Token:       "bssci.error.packet_counter_collision",
		Message:     "Packet counter collision detected during deduplication",
		SpecSection: "§5.10",
		Severity:    SeverityError,
	},

	// Version and protocol compatibility errors
	errVersionIncompatible: {
		Token:       "bssci.error.version_incompatible",
		Message:     "Version incompatible",
		SpecSection: "§4",
		Severity:    "protocol_violation",
	},
	errUUIDDataNil: {
		Token:       "bssci.error.uuid_data_nil",
		Message:     "UUID data is nil",
		SpecSection: "§5.3.1",
		Severity:    SeverityError,
	},
	errSCOperationIDMustNotIncrease: {
		Token:       "bssci.error.sc_operation_id_must_not_increase",
		Message:     "Service center operation ID must not increase",
		SpecSection: "§5.2",
		Severity:    "protocol_violation",
	},

	// Propagation and operation failures
	errOperationFailed: {
		Token:       "bssci.error.operation_failed",
		Message:     "Operation failed",
		SpecSection: "§5.17",
		Severity:    SeverityError,
	},
	errFailedToSendError: {
		Token:       "bssci.error.failed_to_send_error",
		Message:     "Failed to send error",
		SpecSection: "§5.17.1",
		Severity:    SeverityError,
	},
	errBaseStationReportedError: {
		Token:       "bssci.error.base_station_reported_error",
		Message:     "Base station reported error",
		SpecSection: "§5.17.1",
		Severity:    SeverityError,
	},

	// Variable MAC (VM) operation errors
	errVMOperationSentByBS: {
		Token:       "bssci.error.vm_operation_sent_by_bs",
		Message:     "VM operation should be sent by Service Center, not received from Base Station",
		SpecSection: "VM attachment 1.0.0 §3",
		Severity:    "protocol_violation",
	},
	errMissingRxTime: {
		Token:       "bssci.error.missing_rx_time",
		Message:     "Missing rxTime in VM uplink data",
		SpecSection: "§5.6.1, §5.7.1, §5.10.1",
		Severity:    SeverityError,
	},
	errFailedToSendVMActivate: {
		Token:       "bssci.error.failed_to_send_vm_activate",
		Message:     "Failed to send VM activate",
		SpecSection: "VM attachment 1.0.0 §3.2.1",
		Severity:    SeverityError,
	},
	errFailedToSendVMDeactivate: {
		Token:       "bssci.error.failed_to_send_vm_deactivate",
		Message:     "Failed to send VM deactivate",
		SpecSection: "VM attachment 1.0.0 §3.3.1",
		Severity:    SeverityError,
	},
	errFailedToSendVMStatus: {
		Token:       "bssci.error.failed_to_send_vm_status",
		Message:     "Failed to send VM status",
		SpecSection: "VM attachment 1.0.0 §3.4.1",
		Severity:    SeverityError,
	},
	errFailedToSendVMDlData: {
		Token:       "bssci.error.failed_to_send_vm_dl_data",
		Message:     "Failed to send VM downlink data",
		SpecSection: "VM attachment 1.0.0 §3.6.1",
		Severity:    SeverityError,
	},

	// Uplink transmit errors
	errNwkSnKeyInvalidLength: {
		Token:       "bssci.error.nwk_sn_key_invalid_length",
		Message:     "nwkSnKey must be exactly 16 bytes",
		SpecSection: "§5.6.2, §5.11.1",
		Severity:    SeverityError,
	},
	errSessionNotReady: {
		Token:       "bssci.error.session_not_ready",
		Message:     "Base station session not ready - handshake incomplete",
		SpecSection: "§5.3 (connect), §5.16 (DL RX status query)",
		Severity:    SeverityError,
	},
	errSessionNotBidirectional: {
		Token:       "bssci.error.session_not_bidirectional",
		Message:     "Base station does not support bidirectional operations",
		SpecSection: "§5.16 (DL RX status query), bidirectional capability check",
		Severity:    SeverityError,
	},
	errServingStationLookupFailed: {
		Token:       errServingStationLookupFailed,
		Message:     "Failed to look up the base station serving the endpoint",
		SpecSection: "§5.12 (DL data queue), radio §3.6.1 (DL window)",
		Severity:    SeverityError,
	},
	errFailedToSendULDataTransmitComplete: {
		Token:       "bssci.error.failed_to_send_ul_data_transmit_complete",
		Message:     "Failed to send UL data transmit completion",
		SpecSection: "§5.11.3",
		Severity:    SeverityError,
	},
	errFailedToDecryptKey: {
		Token:       "bssci.error.failed_to_decrypt_key",
		Message:     "Failed to decrypt key",
		SpecSection: "§5.8, §5.11",
		Severity:    SeverityError,
	},
	errMissingEncryptedKey: {
		Token:       "bssci.error.missing_encrypted_key",
		Message:     "Encrypted key missing from metadata",
		SpecSection: "§5.8, §5.11",
		Severity:    SeverityError,
	},
	errFailedToDecodeUserData: {
		Token:       "bssci.error.failed_to_decode_user_data",
		Message:     "Failed to decode userData",
		SpecSection: "§5.11",
		Severity:    SeverityError,
	},
	errFailedToSendULTransmit: {
		Token:       "bssci.error.failed_to_send_ul_transmit",
		Message:     "Failed to send UL transmit to BS",
		SpecSection: "§5.11",
		Severity:    SeverityError,
	},
	errMissingAttachCnt: {
		Token:       "bssci.error.missing_attach_cnt",
		Message:     "Missing mandatory field: attachCnt",
		SpecSection: "§5.6.1",
		Severity:    "protocol_violation",
	},
	errMissingNonce: {
		Token:       "bssci.error.missing_nonce",
		Message:     "Missing or invalid mandatory field: nonce (must be 4 bytes)",
		SpecSection: "§5.6.1",
		Severity:    "protocol_violation",
	},
	errMissingSign: {
		Token:       "bssci.error.missing_sign",
		Message:     "Missing or invalid mandatory field: sign (must be 4 bytes)",
		SpecSection: "§5.6.1, §5.7.1",
		Severity:    "protocol_violation",
	},
	errInvalidSignature: {
		Token:       "bssci.error.invalid_signature",
		Message:     "Attach signature validation failed",
		SpecSection: "§5.6.1, §5.7.1",
		Severity:    "protocol_violation",
	},
	errInvalidAttachCntRange: {
		Token:       "bssci.error.invalid_attach_cnt_range",
		Message:     "attachCnt must be 24-bit unsigned (0 to 16777215)",
		SpecSection: "§5.6.1",
		Severity:    SeverityError,
	},
	errInvalidNonceElement: {
		Token:       "bssci.error.invalid_nonce_element",
		Message:     "nonce array elements must be integers 0-255",
		SpecSection: "§5.6.1",
		Severity:    SeverityError,
	},
	errInvalidSignElement: {
		Token:       "bssci.error.invalid_sign_element",
		Message:     "sign array elements must be integers 0-255",
		SpecSection: "§5.6.1",
		Severity:    SeverityError,
	},
	errAttachCounterNotMonotonic: {
		Token:       "bssci.error.attach_counter_not_monotonic",
		Message:     "attachCnt must be greater than previous value (replay protection)",
		SpecSection: "§5.6.1",
		Severity:    "security",
	},
	errJoinNotAllowed: {
		Token:       "bssci.error.join_not_allowed",
		Message:     "the endpoint does not join over the air",
		SpecSection: "§5.6.1",
		Severity:    SeverityError,
	},
	errJoinInProgress: {
		Token:       "bssci.error.join_in_progress",
		Message:     "another base station answers this join",
		SpecSection: "§5.6.1",
		Severity:    SeverityError,
	},
	errInvalidSnrValue: {
		Token:       "bssci.error.invalid_snr_value",
		Message:     "Missing or invalid mandatory field: snr (must be numeric)",
		SpecSection: "§5.6.1, §5.7.1, §5.10.1",
		Severity:    "protocol_violation",
	},
	errInvalidRssiValue: {
		Token:       "bssci.error.invalid_rssi_value",
		Message:     "Missing or invalid mandatory field: rssi (must be numeric)",
		SpecSection: "§5.6.1, §5.7.1, §5.10.1",
		Severity:    "protocol_violation",
	},
	errInvalidEqSnrValue: {
		Token:       "bssci.error.invalid_eqsnr_value",
		Message:     "Invalid value type for optional field: eqSnr (must be numeric)",
		SpecSection: "§5.6.1, §5.7.1, §5.10.1",
		Severity:    "protocol_violation",
	},
	errInvalidSubpackets: {
		Token:       "bssci.error.invalid_subpackets",
		Message:     "Invalid optional field: subpackets (snr, rssi and frequency must be numeric arrays of one non-zero length, phase of the same length)",
		SpecSection: "§5.10.1",
		Severity:    "protocol_violation",
	},
	errULUserDataTooLong: {
		Token:       "bssci.error.ul_user_data_too_long",
		Message:     "Uplink userData exceeds the 245-byte payload maximum (BS CVT rev1.0.0 Table 6)",
		SpecSection: "§5.10.1, §5.11.1",
		Severity:    "protocol_violation",
	},
	errEndpointNotProvisioned: {
		Token:       "bssci.error.endpoint_not_provisioned",
		Message:     "Endpoint not provisioned",
		SpecSection: "§5.6",
		Severity:    SeverityError,
	},
	errRoamingNotAllowed: {
		Token:       "bssci.error.roaming_not_allowed",
		Message:     "Roaming not allowed between tenants",
		SpecSection: "§5.10 (roaming)",
		Severity:    SeverityError,
	},
	errResponseExpRequiresDlOpen: {
		Token:       "bssci.error.response_exp_requires_dl_open",
		Message:     "responseExp flag requires dlOpen flag per MIOTY Radio Protocol §3.6.5.1",
		SpecSection: "§5.10.1",
		Severity:    "protocol_violation",
	},
	errRxTimeExceedsMaximum: {
		Token:       "bssci.error.rx_time_exceeds_maximum",
		Message:     "rxTime value exceeds maximum",
		SpecSection: "§5.10.1",
		Severity:    "protocol_violation",
	},
	errInvalidRxTimeFormat: {
		Token:       "bssci.error.invalid_rx_time_format",
		Message:     "Invalid rxTime format",
		SpecSection: "§5.10.1",
		Severity:    "protocol_violation",
	},
	errInvalidRxTimeValue: {
		Token:       "bssci.error.invalid_rx_time_value",
		Message:     "Invalid rxTime value: must be positive",
		SpecSection: "§5.10.1",
		Severity:    "protocol_violation",
	},
	errFailedToPersistULData: {
		Token:       "bssci.error.failed_to_persist_ul_data",
		Message:     "Failed to persist UL data",
		SpecSection: "§5.10",
		Severity:    SeverityError,
	},
	errFailedToResolveEndpointTenant: {
		Token:       "bssci.error.failed_to_resolve_endpoint_tenant",
		Message:     "Failed to resolve endpoint tenant for UL data - database error",
		SpecSection: "§5.10",
		Severity:    SeverityError,
	},
	errUnsupportedSublayerPrefix: {
		Token:       "bssci.error.unsupported_sublayer_prefix",
		Message:     "Unsupported sublayer prefix in command",
		SpecSection: "§2.1",
		Severity:    "protocol_violation",
	},
	errUnsupportedCommand: {
		Token:       "bssci.error.unsupported_command",
		Message:     "Unsupported command",
		SpecSection: "§5.2",
		Severity:    "protocol_violation",
	},

	// Status operation errors
	errFailedToSendStatusRequest: {
		Token:       "bssci.error.failed_to_send_status_request",
		Message:     "Failed to send status request",
		SpecSection: "§5.5",
		Severity:    SeverityError,
	},
	errFailedToPersistPendingStatusOperation: {
		Token:       "bssci.error.failed_to_persist_pending_status_operation",
		Message:     "Failed to persist pending status operation",
		SpecSection: "§5.5",
		Severity:    SeverityError,
	},
	errPendingOpSessionNotPersisted: {
		Token:       "bssci.error.pending_op_session_not_persisted",
		Message:     "SC operation requires a persisted session before its recovery record can be written",
		SpecSection: "§5.2",
		Severity:    SeverityError,
	},
	errFailedToPersistPendingOperation: {
		Token:       "bssci.error.failed_to_persist_pending_operation",
		Message:     "Failed to persist pending operation recovery record",
		SpecSection: "§5.2",
		Severity:    SeverityError,
	},
	errFailedToPersistSessionCounters: {
		Token:       "bssci.error.failed_to_persist_session_counters",
		Message:     "Failed to persist session operation counters",
		SpecSection: "§5.2",
		Severity:    SeverityError,
	},
	errFailedToPersistDLRxCorrelation: {
		Token:       "bssci.error.failed_to_persist_dlrx_correlation",
		Message:     "Failed to persist DL RX status query correlation record",
		SpecSection: "§5.16",
		Severity:    SeverityError,
	},
	errMissingStatusCode: {
		Token:       "bssci.error.missing_status_code",
		Message:     "Missing mandatory field: code",
		SpecSection: "§5.5.2",
		Severity:    "protocol_violation",
	},
	errMissingStatusMessage: {
		Token:       "bssci.error.missing_status_message",
		Message:     "Missing mandatory field: message",
		SpecSection: "§5.5.2",
		Severity:    "protocol_violation",
	},
	errMissingStatusTime: {
		Token:       "bssci.error.missing_status_time",
		Message:     "Missing mandatory field: time",
		SpecSection: "§5.5.2",
		Severity:    "protocol_violation",
	},
	errMissingStatusDutyCycle: {
		Token:       "bssci.error.missing_status_duty_cycle",
		Message:     "Missing mandatory field: dutyCycle",
		SpecSection: "§5.5.2",
		Severity:    "protocol_violation",
	},

	// Management HTTP API errors
	ErrMgmtMethodNotAllowed: {
		Token:       "bssci.mgmt.method_not_allowed",
		Message:     "Method not allowed",
		SpecSection: "§5.8, §5.9", // Attach/detach propagation endpoints
		Severity:    SeverityError,
	},
	ErrMgmtSessionIDRequired: {
		Token:       "bssci.mgmt.session_id_required",
		Message:     "session_id query parameter required",
		SpecSection: "§5.3", // Session management
		Severity:    SeverityError,
	},
	ErrMgmtInvalidRequestBody: {
		Token:       "bssci.mgmt.invalid_request_body",
		Message:     "Invalid request body",
		SpecSection: "§5.8, §5.9",
		Severity:    SeverityError,
	},
	ErrMgmtInvalidNwkSnKeyEncoding: {
		Token:       "bssci.mgmt.invalid_nwk_sn_key_encoding",
		Message:     "Invalid nwkSnKey encoding",
		SpecSection: "§5.8.1", // Network session key requirements
		Severity:    SeverityError,
	},
	ErrMgmtInvalidNwkSnKeyLength: {
		Token:       "bssci.mgmt.invalid_nwk_sn_key_length",
		Message:     "nwkSnKey must be exactly 16 bytes",
		SpecSection: "§5.8.1",
		Severity:    "protocol_violation",
	},
	ErrMgmtAttachPropagateFailed: {
		Token:       "bssci.mgmt.attach_propagate_failed",
		Message:     "Failed to send attach propagate",
		SpecSection: "§5.8",
		Severity:    SeverityError,
	},
	ErrMgmtDetachPropagateFailed: {
		Token:       "bssci.mgmt.detach_propagate_failed",
		Message:     "Failed to send detach propagate",
		SpecSection: "§5.9",
		Severity:    SeverityError,
	},
	ErrMgmtJSONEncodeFailed: {
		Token:       "bssci.mgmt.json_encode_failed",
		Message:     "Failed to encode JSON response",
		SpecSection: "N/A", // Message encoding
		Severity:    SeverityError,
	},
	ErrMgmtFailedToBindAddress: {
		Token:       "bssci.mgmt.failed_to_bind_address",
		Message:     "Failed to bind to management API address",
		SpecSection: "N/A", // Infrastructure, not protocol
		Severity:    SeverityError,
	},
	ErrMgmtServerFailed: {
		Token:       "bssci.mgmt.server_failed",
		Message:     "Management HTTP server failed",
		SpecSection: "N/A",
		Severity:    SeverityError,
	},

	// Type conversion and validation errors
	errInvalidFieldValue: {
		Token:       "bssci.error.invalid_field_value",
		Message:     "Field value out of valid range for MIOTY type encoding",
		SpecSection: "§4.4",
		Severity:    "protocol_violation",
	},

	// Organization context enforcement

	// Float validation errors (BSSCI §5.15.1)
	errInvalidFloatNaN: {
		Token:       "bssci.err.invalid_float_nan",
		Message:     "Float field contains NaN",
		SpecSection: "§5.15.1",
		Severity:    "protocol_violation",
	},
	errInvalidFloatInf: {
		Token:       "bssci.err.invalid_float_inf",
		Message:     "Float field contains infinity",
		SpecSection: "§5.15.1",
		Severity:    "protocol_violation",
	},
	errFloatOutOfRange: {
		Token:       "bssci.err.float_out_of_range",
		Message:     "Float field outside valid range",
		SpecSection: "§5.15.1",
		Severity:    "protocol_violation",
	},

	// Outbound message validation errors (BSSCI §4.5)
	errOutboundMissingCommand: {
		Token:       "bssci.error.outbound_missing_command",
		Message:     "outbound message missing command field",
		SpecSection: "§4.5",
		Severity:    "protocol_violation",
	},
	errOutboundMissingField: {
		Token:       "bssci.error.outbound_missing_field",
		Message:     "outbound message missing mandatory field",
		SpecSection: "§4.5",
		Severity:    "protocol_violation",
	},
	errOutboundMissingMandatoryField: {
		Token:       "bssci.error.outbound_missing_mandatory_field",
		Message:     "outbound message missing mandatory non-optional field per specification",
		SpecSection: "§4.5, §5",
		Severity:    "protocol_violation",
	},
	errOutboundExtraField: {
		Token:       "bssci.error.outbound_extra_field",
		Message:     "outbound message contains non-specification field",
		SpecSection: "§4.5",
		Severity:    "protocol_violation",
	},
	errOutboundUnknownCommand: {
		Token:       "bssci.error.outbound_unknown_command",
		Message:     "outbound command not in specification catalog",
		SpecSection: "§4.5",
		Severity:    "protocol_violation",
	},
	errOutboundMarshalFailed: {
		Token:       "bssci.error.outbound_marshal_failed",
		Message:     "outbound message failed type conversion for validation",
		SpecSection: "§4.5",
		Severity:    "internal_error",
	},
	errOutboundInvalidFieldType: {
		Token:       "bssci.error.outbound_invalid_field_type",
		Message:     "outbound message field has invalid type (expected numeric type for opId)",
		SpecSection: "§4.5",
		Severity:    "protocol_violation",
	},

	// Unknown/generic errors
}

// unknownErrorDefinitionMessage and specSectionErrorHandling back the
// fallback definition returned for tokens missing from the catalog.
const (
	unknownErrorDefinitionMessage = "Unknown error"
	specSectionErrorHandling      = "§5.17"
)

// GetErrorDefinition retrieves the error definition for a given token
// Returns a default definition if token not found
func GetErrorDefinition(token string) ErrorDefinition {
	if def, ok := errorDefinitions[token]; ok {
		return def
	}
	// Return default for unknown tokens
	return ErrorDefinition{
		Token:       token,
		Message:     unknownErrorDefinitionMessage,
		SpecSection: specSectionErrorHandling,
		Severity:    SeverityError,
	}
}

// ResolveErrorMessage returns the human-readable message for an error token
func ResolveErrorMessage(token string) string {
	return GetErrorDefinition(token).Message
}
