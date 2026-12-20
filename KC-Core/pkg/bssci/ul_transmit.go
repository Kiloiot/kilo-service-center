package bssci

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/scheduler" // Import neutral scheduler contracts
	dbconfig "github.com/Kiloiot/kilo-service-center/KC-DB/common/config"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

// ============================================================================
// Sentinel Errors for Base Station Selection and Scheduling
// ============================================================================
//
// These exported errors enable proper error classification across SCACI and gRPC layers,
// ensuring correct SCACI §3.9 error semantics. Use errors.Is() to detect these conditions
// and map them to appropriate POSIX codes or gRPC status codes.

var (
	// ErrNoBidirectionalBaseStations indicates no bidirectional base stations are available
	// for downlink transmission. This is a temporary condition - the AC should retry later.
	// SCACI mapping: POSIX_EAGAIN (11)
	// gRPC mapping: codes.Unavailable or codes.FailedPrecondition
	ErrNoBidirectionalBaseStations = errors.New("no bidirectional base stations available")

	// ErrBaseStationUnavailable indicates a specific requested base station is not available
	// (disconnected, not bidirectional, or handshake incomplete). This is resource-missing condition.
	// SCACI mapping: POSIX_ENOENT (2)
	// gRPC mapping: codes.NotFound or codes.FailedPrecondition
	ErrBaseStationUnavailable = errors.New("base station not available")

	// ErrBaseStationTenantMismatch indicates the requested base station is
	// another tenant's: a ulDataTx leaves only through the caller's own
	// stations. Callers answer it as an unknown base station.
	ErrBaseStationTenantMismatch = errors.New(ResolveErrorMessage(errBaseStationTenantMismatch))

	// ErrEndpointNotOwned indicates the caller does not own the endpoint a
	// ulDataTx names. Callers answer it as an unknown endpoint.
	ErrEndpointNotOwned = errors.New(ResolveErrorMessage(errEndpointNotOwned))

	// ErrULUserDataTooLong refuses a ulDataTx payload no telegram can carry.
	ErrULUserDataTooLong = errors.New(ResolveErrorMessage(errULUserDataTooLong))

	// ErrSessionNotFound indicates the requested base station session does not exist.
	// This occurs when attempting DL operations to a base station that is not connected.
	// gRPC mapping: codes.NotFound
	ErrSessionNotFound = errors.New("session not found")

	// ErrSessionNotReady indicates the session handshake is not complete (BSSCI §5.3).
	// This occurs when attempting DL operations before the base station has completed the connect handshake.
	// gRPC mapping: codes.FailedPrecondition
	ErrSessionNotReady = errors.New("session not ready")

	// ErrSessionNotBidirectional indicates the session does not support bidirectional operations.
	// This occurs when attempting DL operations on a base station that only supports uplink.
	// gRPC mapping: codes.FailedPrecondition
	ErrSessionNotBidirectional = errors.New("session not bidirectional")
)

// ============================================================================
// BSSCI 5.11 UL Data Transmit Operations (SC → BS)
// ============================================================================

// SendULDataTransmit initiates a Service Center to Base Station uplink data transmission
// per MIOTY BSSCI v1.0.0 Section 5.11
// Returns the operation ID and error
func (s *Server) SendULDataTransmit(sessionID string, epEui uint64, nwkSnKey []byte,
	shAddr uint16, packetCnt uint32, userData []byte, profile string, format uint8,
) (int64, error) {
	session, err := s.validateULTransmitSession(sessionID, nwkSnKey)
	if err != nil {
		return 0, err
	}

	// Durable order (BSSCI rev1 §5.2): allocate the ID, persist
	// the counter, persist the pending record, then write the frame. The
	// counter is never rolled back.
	opId, err := s.pendingOps.begin(s.sessionContext(session), session)
	if err != nil {
		return 0, err
	}

	encryptedKeyForStorage, err := s.encryptULKeyForStorage(session, sessionID, nwkSnKey)
	if err != nil {
		return 0, err
	}

	msg := buildULDataTxMessage(opId, epEui, nwkSnKey, userData, shAddr, packetCnt, profile, format)

	// Create EUI bytes for storage
	euiBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(euiBytes, epEui)

	metadata := buildULDataTxMetadata(userData, shAddr, packetCnt, profile, format,
		encryptedKeyForStorage)
	sanitizedMsg := buildSanitizedULDataTxMessage(opId, epEui, shAddr, packetCnt, profile, format)

	// The recovery record must be durable before the frame is written; a
	// persistence failure aborts the send, leaving only a consumed-ID gap.
	if err := s.pendingOps.persist(s.safeCtx(), session, opId, mioty.CmdULDataTransmit,
		sanitizedMsg, euiBytes, metadata); err != nil {
		s.logger.ErrorContext(s.sessionContext(session), LogBSSCIFailedToPersistULDataTxOperation,
			logger.FieldSessionID, sessionID,
			logger.FieldOpID, opId,
			logger.FieldError, err)
		return 0, err
	}

	s.logger.InfoContext(s.sessionContext(session), LogBSSCISendingULDataTransmit,
		logger.FieldSessionID, sessionID,
		logger.FieldOpID, opId,
		logger.FieldEpEui, epEui,
		logger.FieldPacketCnt, packetCnt,
		logger.FieldShAddr, shAddr,
		logger.FieldUserDataLen, len(userData))

	// Send message with CLEAR key to base station
	if err := s.sendMessage(session, msg); err != nil {
		s.handleULDataTxSendFailure(session, opId, err)
		return 0, err
	}

	return opId, nil
}

// validateULTransmitSession resolves the session and checks the §5.11
// preconditions: handshake completion (BSSCI-R1-5.3-03), bidirectional support,
// and network session key length.
func (s *Server) validateULTransmitSession(sessionID string, nwkSnKey []byte) (*Session, error) {
	session, exists := s.sessions.get(sessionID)

	if !exists {
		return nil, fmt.Errorf("%s: %s", ResolveErrorMessage(errSessionNotFound), sessionID)
	}

	if !session.HandshakeComplete {
		s.logger.WarnContext(s.sessionContext(session), LogBSSCIConnectHandshakeNotComplete,
			logger.FieldSessionID, sessionID,
			logger.FieldBsEui, session.BaseStationEUI)
		return nil, fmt.Errorf(errFmtTokenForSession, ResolveErrorMessage(errHandshakeNotComplete), sessionID)
	}

	if !session.Bidirectional {
		s.logger.WarnContext(s.sessionContext(session), LogBSSCIBaseStationDoesNotSupportBidi,
			logger.FieldSessionID, sessionID,
			logger.FieldBsEui, session.BaseStationEUI)
		return nil, fmt.Errorf("%s %s", ResolveErrorMessage(errBaseStationNotBidirectional), mioty.FormatEUI64(session.BaseStationEUI))
	}

	if len(nwkSnKey) != 16 {
		return nil, fmt.Errorf(errFmtTokenGotValue, ResolveErrorMessage(errNwkSnKeyInvalidLength), len(nwkSnKey))
	}

	return session, nil
}

// encryptULKeyForStorage encrypts the network session key for persistence in
// the pending-operation recovery record ONLY (never for transmission). The key
// is stored as a keycrypto envelope; there is no plaintext fallback.
func (s *Server) encryptULKeyForStorage(session *Session, sessionID string, nwkSnKey []byte) (string, error) {
	if s.cipher == nil {
		return "", errCipherRequired
	}
	envelope, err := s.cipher.EncryptString(nwkSnKey)
	if err != nil {
		s.logger.ErrorContext(s.sessionContext(session), LogBSSCIFailedToEncryptNetworkSessionKey,
			logger.FieldError, err,
			logger.FieldSessionID, sessionID)
		return "", fmt.Errorf(errFmtEncryptNetworkSessionKey, err)
	}
	return envelope, nil
}

// bytesToNumericArray converts raw bytes to the Numeric[n] array shape the
// BSSCI wire protocol expects.
func bytesToNumericArray(data []byte) []interface{} {
	arr := make([]interface{}, len(data))
	for i := range data {
		arr[i] = uint8(data[i])
	}
	return arr
}

// buildULDataTxMessage assembles the ulDataTx wire message per MIOTY BSSCI
// spec Section 5.11.1, carrying the CLEAR key as a Numeric[16] array.
func buildULDataTxMessage(opId int64, epEui uint64, nwkSnKey, userData []byte,
	shAddr uint16, packetCnt uint32, profile string, format uint8,
) map[string]interface{} {
	msg := map[string]interface{}{
		"command":   mioty.CmdULDataTransmit,
		"opId":      opId,
		"epEui":     epEui,                         // Numeric[8] per spec
		"nwkSnKey":  bytesToNumericArray(nwkSnKey), // CLEAR key as Numeric[16] array
		"shAddr":    shAddr,                        // uint16 per spec
		"packetCnt": packetCnt,                     // uint32 per spec
		"userData":  bytesToNumericArray(userData), // Numeric[n] array per spec
	}
	if format > 0 {
		msg["format"] = format
	}
	if profile != "" {
		msg["profile"] = profile
	}
	return msg
}

// buildULDataTxMetadata builds the pending-operation metadata carrying the
// encrypted key and userData.
func buildULDataTxMetadata(userData []byte, shAddr uint16, packetCnt uint32,
	profile string, format uint8, encryptedKey string,
) map[string]interface{} {
	userDataB64 := base64.StdEncoding.EncodeToString(userData)
	return map[string]interface{}{
		"packetCnt":    packetCnt,
		"shAddr":       shAddr,
		"format":       format,
		"profile":      profile,
		"encryptedKey": encryptedKey, // keycrypto envelope (text form)
		"userData":     userDataB64,
		"data":         userDataB64, // Also store as "data" for PendingOperation.Data population
	}
}

// buildSanitizedULDataTxMessage builds the persistence copy of the ulDataTx
// message without the raw key, which lives only in encrypted metadata.
func buildSanitizedULDataTxMessage(opId int64, epEui uint64, shAddr uint16,
	packetCnt uint32, profile string, format uint8,
) map[string]interface{} {
	sanitizedMsg := map[string]interface{}{
		"command":   mioty.CmdULDataTransmit,
		"opId":      opId,
		"epEui":     epEui,
		"shAddr":    shAddr,
		"packetCnt": packetCnt,
		"format":    format,
	}
	if profile != "" {
		sanitizedMsg["profile"] = profile
	}
	return sanitizedMsg
}

// handleULDataTxSendFailure reconciles the pending operation after a failed
// frame write: an ambiguous write keeps the pending row for resume reissue and
// closes the transport, while a clean failure removes the recovery row.
func (s *Server) handleULDataTxSendFailure(session *Session, opId int64, err error) {
	if errors.Is(err, ErrAmbiguousWrite) {
		// The frame may be partially on the wire: keep the pending row for
		// resume reissue with the original ID and close the transport.
		s.closeTransportAfterWriteFailure(session, opId, err)
		return
	}
	if cleanupErr := s.pendingOps.remove(s.sessionContext(session), session, opId); cleanupErr != nil {
		// Nothing reached the wire; the recovery row is removed.
		s.logger.ErrorContext(s.sessionContext(session), LogBSSCIFailedToRemovePendingOperationAfterSendFailure,
			logger.FieldSessionID, session.DbSessionID,
			logger.FieldOpID, opId,
			logger.FieldError, cleanupErr)
	}
}

// handleULDataTxResponse handles the base station's response to ulDataTx
// per MIOTY BSSCI v1.0.0 Section 5.11.2
func (s *Server) handleULDataTxResponse(session *Session, msg *Message, data map[string]interface{}) error {
	s.logger.InfoContext(s.sessionContext(session), LogBSSCIReceivedULDataTransmitResponse,
		logger.FieldSessionID, session.ID,
		logger.FieldOpID, msg.OpId)

	// Extract result code if present
	var resultCode int
	if result, ok := data["result"].(float64); ok {
		resultCode = int(result)
		s.logger.InfoContext(s.sessionContext(session), LogBSSCIULDataTransmitResponseResult,
			logger.FieldSessionID, session.ID,
			logger.FieldOpID, msg.OpId,
			logger.FieldResult, resultCode)
	}

	// BSSCI three-way handshake: Service Center must send ulDataTxCmp after ulDataTxRsp
	completionMsg := map[string]interface{}{
		"command": mioty.CmdULDataTransmitComplete,
		"opId":    msg.OpId,
	}

	s.logger.DebugContext(s.sessionContext(session), LogBSSCISendingULDataTransmitComplete,
		logger.FieldSessionID, session.ID,
		logger.FieldOpID, msg.OpId)

	// Send the completion message and bail out early on error
	if err := s.sendMessage(session, completionMsg); err != nil {
		return fmt.Errorf("%s: %w", ResolveErrorMessage(errFailedToSendULDataTransmitComplete), err)
	}

	// Now perform the cleanup that would happen in handleULDataTxComplete
	return s.handleULDataTxComplete(session, msg, data)
}

// handleULDataTxComplete handles the completion of the ulDataTx three-way handshake
// per MIOTY BSSCI v1.0.0 Section 5.11.3
func (s *Server) handleULDataTxComplete(session *Session, msg *Message, _ map[string]interface{}) error {
	s.logger.InfoContext(s.sessionContext(session), LogBSSCIReceivedULDataTransmitCompletion,
		logger.FieldSessionID, session.ID,
		logger.FieldOpID, msg.OpId)

	pendingOp, err := s.statusSvc.GetPendingOperation(session, msg.OpId)
	if err != nil {
		s.logger.WarnContext(s.sessionContext(session), LogBSSCIFailedToGetPendingOperation,
			logger.FieldOpID, msg.OpId, logger.FieldError, err)
	}

	if pendingOp == nil {
		s.logger.WarnContext(s.sessionContext(session), LogBSSCINoPendingOperationForULTransmitComplete,
			logger.FieldSessionID, session.ID,
			logger.FieldOpID, msg.OpId)
		return nil
	}

	// Remove from database pending operations using canonical helper
	// BSSCI §§5.11-5.12.3 Gap 1: StatusService handles both DB and memory cleanup
	if err := s.pendingOps.remove(s.sessionContext(session), session, msg.OpId); err != nil {
		s.logger.ErrorContext(s.sessionContext(session), LogBSSCIFailedToRemovePendingULTransmitOperation,
			logger.FieldSessionID, session.ID,
			logger.FieldOpID, msg.OpId,
			logger.FieldError, err)
	}

	// Extract endpoint EUI for logging
	var epEui uint64
	if len(pendingOp.Endpoint) == 8 {
		epEui = binary.BigEndian.Uint64(pendingOp.Endpoint)
	}

	s.logger.InfoContext(s.sessionContext(session), LogBSSCIULDataTransmitThreeWayHandshakeCompleted,
		logger.FieldSessionID, session.ID,
		logger.FieldOpID, msg.OpId,
		logger.FieldEpEui, epEui)

	return nil
}

// reconstitueULDataTxMessage reconstitutes a ulDataTx message from sanitized storage
// This is used during session resume to rebuild the message with the decrypted key
func (s *Server) reconstitueULDataTxMessage(sanitizedMsg map[string]interface{}, metadata map[string]interface{}, pendingOp *PendingOperation) (map[string]interface{}, error) {
	// Create enriched context for logging, rooted in the server lifecycle context
	// so resume-time reconstruction stops when the server stops.
	ctx := pkgcontext.WithTenantID(s.safeCtx(), s.tenantID)

	// Start with the sanitized message
	msg := make(map[string]interface{})
	for k, v := range sanitizedMsg {
		msg[k] = v
	}

	// Extract and decrypt the key from metadata. Pending operations store the
	// key as a keycrypto envelope in JSON metadata. A record persisted before
	// key sanitization carries no envelope and still holds the key in the
	// message itself, so it passes through unchanged.
	if encKeyStr, ok := metadata["encryptedKey"].(string); ok {
		if s.cipher == nil {
			return nil, errCipherRequired
		}
		clearKey, err := s.cipher.DecryptString(encKeyStr)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ResolveErrorMessage(errFailedToDecryptKey), err)
		}

		// Convert to Numeric[16] array for wire protocol
		nwkSnKeyArray := make([]interface{}, dbconfig.SessionKeySize)
		for i := 0; i < dbconfig.SessionKeySize && i < len(clearKey); i++ {
			nwkSnKeyArray[i] = uint8(clearKey[i])
		}
		msg["nwkSnKey"] = nwkSnKeyArray
	} else if _, hasKey := msg["nwkSnKey"]; !hasKey {
		return nil, fmt.Errorf("%s", ResolveErrorMessage(errMissingEncryptedKey))
	}

	// Restore userData from metadata, with fallback to PendingOperation.Data for legacy ops
	if userDataStr, ok := metadata["userData"].(string); ok {
		userData, err := base64.StdEncoding.DecodeString(userDataStr)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ResolveErrorMessage(errFailedToDecodeUserData), err)
		}
		// Convert userData to Numeric[n] array for wire protocol (BSSCI-3.11.1)
		userDataArray := make([]interface{}, len(userData))
		for i := 0; i < len(userData); i++ {
			userDataArray[i] = uint8(userData[i])
		}
		msg["userData"] = userDataArray
	} else {
		// For legacy operations, userData might not be in metadata
		// Try to use PendingOperation.Data if available
		if pendingOp != nil && len(pendingOp.Data) > 0 {
			s.logger.InfoContext(ctx, LogBSSCIUserDataMissingFromMetadata,
				logger.FieldDataLen, len(pendingOp.Data),
				logger.FieldOpID, pendingOp.OperationID)
			// Convert to Numeric[n] array for wire protocol (BSSCI-3.11.1)
			userDataArray := make([]interface{}, len(pendingOp.Data))
			for i := 0; i < len(pendingOp.Data); i++ {
				userDataArray[i] = uint8(pendingOp.Data[i])
			}
			msg["userData"] = userDataArray
		} else {
			// Canonical operation ID coercion covers legacy float64 values and
			// the strict json.Number resume decode
			opId, _ := parseOpID(sanitizedMsg["opId"])

			s.logger.WarnContext(ctx, LogBSSCIUserDataMissingFromBothSources,
				logger.FieldOpID, opId)
			// Empty array is valid for control telegrams (BSSCI-3.11.1)
			msg["userData"] = []interface{}{}
		}
	}

	return msg, nil
}

// requireOwnedEndpoint refuses an endpoint EUI the tenant does not own with
// ErrEndpointNotOwned, the same answer as for an EUI no tenant owns.
func (s *Server) requireOwnedEndpoint(ctx context.Context, tenantID int64, epEUI uint64) error {
	owner, err := s.endpointOwners.ResolveOwner(ctx, storedEUI(epEUI))
	if errors.Is(err, storage.ErrNotFound) || (err == nil && (tenantID <= 0 || owner.TenantID != tenantID)) {
		return ErrEndpointNotOwned
	}
	if err != nil {
		return fmt.Errorf("%s: %w", ResolveErrorMessage(errEndpointNotOwned), err)
	}
	return nil
}

// ScheduleULDataTransmit sends a ulDataTx (BSSCI §5.11) for an endpoint the
// tenant owns through a bidirectional station of the tenant: the named one,
// or its lowest-EUI one when none is named. Both the gRPC and the SCACI entry
// come through here.
//
// Errors: ErrULUserDataTooLong; ErrEndpointNotOwned; scheduler.ErrSchedulerNoResources when the
// tenant has no bidirectional station connected; ErrBaseStationTenantMismatch
// or scheduler.ErrSchedulerResourceMissing for a named station that is
// another tenant's or not available.
func (s *Server) ScheduleULDataTransmit(ctx context.Context, tenantID int64, req *mioty.ULDataTransmit, targetBsEui *uint64) (opId int64, actualBsEui uint64, err error) {
	if len(req.UserData) > mioty.MaxULUserDataBytes {
		return 0, 0, ErrULUserDataTooLong
	}
	if err := s.requireOwnedEndpoint(ctx, tenantID, req.EpEui); err != nil {
		return 0, 0, err
	}
	sessionID, bsEui, err := s.selectBidirectionalSession(tenantID, targetBsEui)
	if err != nil {
		switch {
		case errors.Is(err, ErrNoBidirectionalBaseStations):
			return 0, 0, scheduler.ErrSchedulerNoResources
		case errors.Is(err, ErrBaseStationUnavailable):
			return 0, 0, scheduler.ErrSchedulerResourceMissing
		}
		return 0, 0, err
	}

	// Convert nwkSnKey from [16]byte to []byte
	nwkSnKeyBytes := req.NwkSnKey[:]

	// Handle optional format (default to 0)
	format := uint8(0)
	if req.Format != nil {
		format = *req.Format
	}

	// Handle optional profile (default to empty string)
	profile := ""
	if req.Profile != nil {
		profile = *req.Profile
	}

	// Fan into existing SendULDataTransmit method
	opId, err = s.SendULDataTransmit(
		sessionID,
		req.EpEui,
		nwkSnKeyBytes,
		req.ShAddr,
		req.PacketCnt,
		req.UserData,
		profile,
		format,
	)
	if err != nil {
		return 0, 0, fmt.Errorf("%s: %w", ResolveErrorMessage(errFailedToSendULTransmit), err)
	}

	return opId, bsEui, nil
}
