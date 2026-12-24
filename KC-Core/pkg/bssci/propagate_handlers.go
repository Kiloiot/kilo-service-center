package bssci

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	dbconfig "github.com/Kiloiot/kilo-service-center/KC-DB/common/config"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
	"github.com/Kiloiot/kilo-service-center/pkg/keycrypto"
)

// reconstitueAttachPropagateMessage rebuilds the attachPropagate wire message
// from its sanitized recovery record: the cleartext network key was stripped
// before persistence and lives only as an encrypted envelope in metadata, so
// resume decrypts it and restores the Numeric[16] key array. A record
// persisted before key sanitization carries no envelope and still holds the
// key in the message itself, so it is returned as-is.
func (s *Server) reconstitueAttachPropagateMessage(sanitizedMsg, metadata map[string]interface{}) (map[string]interface{}, error) {
	msg := make(map[string]interface{}, len(sanitizedMsg)+1)
	for k, v := range sanitizedMsg {
		msg[k] = v
	}

	encKeyStr, ok := metadata[metadataKeyEncryptedKey].(string)
	if !ok {
		if _, hasKey := msg[wireFieldNwkSnKey]; hasKey {
			return msg, nil
		}
		return nil, fmt.Errorf("%s", ResolveErrorMessage(errMissingEncryptedKey))
	}
	if s.cipher == nil {
		return nil, errCipherRequired
	}
	// Current records carry the text-envelope form shared with ulDataTx;
	// records written before the unification carry base64 of the binary
	// envelope.
	var clearKey []byte
	var err error
	if keycrypto.IsTextEnvelope(encKeyStr) {
		clearKey, err = s.cipher.DecryptString(encKeyStr)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ResolveErrorMessage(errFailedToDecryptKey), err)
		}
	} else {
		envelope, decodeErr := base64.StdEncoding.DecodeString(encKeyStr)
		if decodeErr != nil {
			return nil, fmt.Errorf("%s: %w", ResolveErrorMessage(errFailedToDecode), decodeErr)
		}
		clearKey, err = s.cipher.Decrypt(envelope)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ResolveErrorMessage(errFailedToDecryptKey), err)
		}
	}

	nwkSnKeyArray := make([]interface{}, dbconfig.SessionKeySize)
	for i := 0; i < dbconfig.SessionKeySize && i < len(clearKey); i++ {
		nwkSnKeyArray[i] = uint8(clearKey[i])
	}
	msg[wireFieldNwkSnKey] = nwkSnKeyArray
	return msg, nil
}

// SendAttachPropagateBySessionID sends one session a stored endpoint's
// attachment decision (BSSCI §5.8).
func (s *Server) SendAttachPropagateBySessionID(ctx context.Context, sessionID string, endpoint *models.EndPoint) error {
	nwkSnKey, err := s.sessionKeys.NetworkSessionKey(ctx, endpoint)
	if errors.Is(err, ErrAwaitingJoin) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", ResolveErrorMessage(errNetworkSessionKeyUnavailable), err)
	}
	return s.SendAttachPropagate(sessionID, AttachPropagateOf(endpoint, nwkSnKey))
}

// SendAttachPropagate sends one session an endpoint's attachment (BSSCI
// §5.8.1), waiting for the station's propagate turn at most
// propagateStationTimeout.
func (s *Server) SendAttachPropagate(sessionID string, p AttachPropagate) error {
	ctx, cancel := context.WithTimeout(s.safeCtx(), propagateStationTimeout)
	defer cancel()
	return s.sendAttachPropagate(ctx, sessionID, p)
}

// sendAttachPropagate writes the attPrp only while the decision it carries
// stands, checked in the station's propagate turn so a detachment or newer
// attachment is never overwritten at the station; a superseded attachment is
// skipped without an error.
func (s *Server) sendAttachPropagate(ctx context.Context, sessionID string, p AttachPropagate) error {
	if len(p.NwkSnKey) != dbconfig.SessionKeySize {
		return fmt.Errorf(errFmtTokenGotBytes, ResolveErrorMessage(errInvalidNwkSnKeyLength), len(p.NwkSnKey))
	}
	if !p.Endpoint.hasOwner() {
		return fmt.Errorf("%s: %s", ResolveErrorMessage(errPropagateOwnerUnknown), mioty.FormatEUI64(p.Endpoint.EUI))
	}
	session, err := s.propagationSession(sessionID)
	if err != nil {
		return err
	}
	release, err := session.takePropagateTurn(ctx)
	if err != nil {
		return fmt.Errorf("%s: %w", ResolveErrorMessage(errPropagateTurnUnavailable), err)
	}
	defer release()

	ownerCtx := pkgcontext.WithTenantID(ctx, p.Endpoint.TenantID)
	stands, err := s.propagatedAttachments.AttachmentStands(ownerCtx, p.Endpoint.TenantID, p.Endpoint.ID, p.Endpoint.DecidedAt)
	if err != nil {
		return fmt.Errorf("%s: %w", ResolveErrorMessage(errAttachmentStandingUnknown), err)
	}
	if !stands {
		s.logger.InfoContext(ownerCtx, LogBSSCIAttachPropagateSuperseded,
			logger.FieldSessionID, sessionID,
			logger.FieldEpEui, p.Endpoint.EUI)
		return nil
	}

	// Durable order (BSSCI rev1 §5.2): allocate the ID, persist
	// the counter, persist the pending record, then write the frame. The
	// counter is never rolled back.
	opID, err := s.pendingOps.begin(s.sessionContext(session), session)
	if err != nil {
		return err
	}

	message := attachPropagateFrame(opID, p)
	s.logger.InfoContext(s.safeCtx(), LogBSSCISendingAttachPropagate,
		logger.FieldSessionID, sessionID,
		logger.FieldEndpointEuiCamel, p.Endpoint.EUI,
		logger.FieldShortAddr, p.ShAddr,
		logger.FieldBidirectional, p.Bidi)

	// The recovery record never carries the cleartext key: it rides as an
	// envelope in the metadata, from which resume reconstitutes the frame.
	encryptedKeyText, err := s.cipher.EncryptString(p.NwkSnKey)
	if err != nil {
		s.logger.ErrorContext(s.safeCtx(), LogBSSCIFailedToEncryptNetworkSessionKey,
			logger.FieldError, err, logger.FieldEpEui, p.Endpoint.EUI)
		if rmErr := s.pendingOps.remove(s.sessionContext(session), session, opID); rmErr != nil {
			s.logger.ErrorContext(s.safeCtx(), LogBSSCIFailedToRemovePendingOperation, logger.FieldError, rmErr)
		}
		return err
	}
	metadata := propagateRecordMetadata(p.Endpoint)
	metadata[metadataKeyEncryptedKey] = encryptedKeyText
	sanitized := make(map[string]interface{}, len(message))
	for k, v := range message {
		if k != wireFieldNwkSnKey {
			sanitized[k] = v
		}
	}
	return s.persistAndSendPropagate(session, opID, mioty.CmdAttachPropagate, message, sanitized, p.Endpoint.EUI, metadata)
}

// propagationSession returns the session a propagate may be sent on: one
// that completed its handshake (BSSCI-R1-5.3-03).
func (s *Server) propagationSession(sessionID string) (*Session, error) {
	session, exists := s.sessions.get(sessionID)
	if !exists {
		return nil, fmt.Errorf("%s: %s", ResolveErrorMessage(errSessionNotFound), sessionID)
	}
	if !session.HandshakeComplete {
		return nil, fmt.Errorf(errFmtTokenForSession, ResolveErrorMessage(errHandshakeNotComplete), sessionID)
	}
	return session, nil
}

// propagateRecordMetadata is the recovery record metadata naming the endpoint,
// its owner when known and the decision the propagate distributes.
func propagateRecordMetadata(endpoint PropagatedEndpoint) map[string]interface{} {
	metadata := map[string]interface{}{models.EventDetailKeyEpEui: mioty.FormatEUI64(endpoint.EUI)}
	if endpoint.TenantID > 0 {
		metadata[metadataKeyTenantID] = endpoint.TenantID
	}
	if endpoint.ID > 0 {
		metadata[metadataKeyEndpointID] = endpoint.ID
	}
	if endpoint.DecidedAt != nil {
		metadata[metadataKeyAttachmentDecidedAt] = endpoint.DecidedAt.UnixNano()
	}
	metadata[metadataKeySetupNumber] = endpoint.SetupNumber
	metadata[metadataKeySessionNumber] = endpoint.SessionNumber
	return metadata
}

// attachPropagateFrame builds the attPrp frame (BSSCI §5.8.1); nwkSnKey is a
// Numeric[16] array, not Binary.
func attachPropagateFrame(opID int64, p AttachPropagate) map[string]interface{} {
	nwkSnKey := make([]interface{}, dbconfig.SessionKeySize)
	for i := range nwkSnKey {
		nwkSnKey[i] = p.NwkSnKey[i]
	}
	return map[string]interface{}{
		"command":         mioty.CmdAttachPropagate,
		"opId":            opID,
		"epEui":           p.Endpoint.EUI,
		"bidi":            p.Bidi,
		wireFieldNwkSnKey: nwkSnKey,
		"shAddr":          p.ShAddr,
		"lastPacketCnt":   p.LastPacketCnt,
		"dualChan":        p.DualChan,
		"repetition":      p.Repetition,
		"wideCarrOff":     p.WideCarrOff,
		"longBlkDist":     p.LongBlkDist,
	}
}

// persistAndSendPropagate makes the recovery record durable, then writes the
// frame; an ambiguous write keeps the record for resume and closes the
// transport, any other failure removes it.
func (s *Server) persistAndSendPropagate(session *Session, opID int64, command string, frame, record map[string]interface{}, endpointEUI uint64, metadata map[string]interface{}) error {
	euiBytes := storedEUI(endpointEUI)
	if err := s.pendingOps.persist(s.safeCtx(), session, opID, command, record, euiBytes[:], metadata); err != nil {
		s.logger.ErrorContext(s.safeCtx(), LogBSSCIFailedToPersistPendingOperation, logger.FieldError, err)
		s.propagateFailed(session)
		return err
	}
	err := s.sendMessage(session, frame)
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrAmbiguousWrite) {
		s.closeTransportAfterWriteFailure(session, opID, err)
		return err
	}
	s.propagateFailed(session)
	if cleanupErr := s.pendingOps.remove(s.sessionContext(session), session, opID); cleanupErr != nil {
		s.logger.ErrorContext(s.safeCtx(), LogBSSCIFailedToClearPersistedPendingOperation,
			logger.FieldSessionID, session.DbSessionID,
			logger.FieldOpID, opID,
			logger.FieldError, cleanupErr)
	}
	return err
}

// handleAttachPropagateResponse answers an attPrpRsp (BSSCI §5.8.2) for an
// attPrp in flight on this session: an accepted one is completed with
// attPrpCmp, a rejected one is replaced by an error.
func (s *Server) handleAttachPropagateResponse(session *Session, msg *Message, data map[string]interface{}) error {
	op := s.propagateInFlight(session, msg, mioty.CmdAttachPropagate)
	if op == nil {
		return nil
	}
	if result := getNumericFieldInt(data, "result", 0); result != 0 {
		return s.rejectPropagate(session, op, result, attachPropagateRejection)
	}
	if err := s.completePropagate(session, msg.OpId, mioty.CmdAttachPropagateComplete,
		LogBSSCIAttachPropagateAcceptedByBaseStation, LogBSSCIFailedToSendAttachPropagateComplete); err != nil {
		return err
	}
	s.settleAttachPropagate(session, op)
	return nil
}

// handleDetachPropagateResponse answers a detPrpRsp (BSSCI §5.9.2) for a
// detPrp in flight on this session; the detachment was recorded before it
// was sent, so completion records only the station's answer.
func (s *Server) handleDetachPropagateResponse(session *Session, msg *Message, data map[string]interface{}) error {
	op := s.propagateInFlight(session, msg, mioty.CmdDetachPropagate)
	if op == nil {
		return nil
	}
	if result := getNumericFieldInt(data, "result", 0); result != 0 {
		return s.rejectPropagate(session, op, result, detachPropagateRejection)
	}
	if err := s.completePropagate(session, msg.OpId, mioty.CmdDetachPropagateComplete,
		LogBSSCIDetachPropagateAcceptedByBaseStation, LogBSSCIFailedToSendDetachPropagateComplete); err != nil {
		return err
	}
	s.settleDetachPropagate(session, op)
	return nil
}

// propagateInFlight returns the recovery record a propagate response answers:
// one on this session for the response's opId whose command is the propagate
// the response belongs to. A response that matches none, repeated or of the
// wrong type, is logged and changes nothing.
func (s *Server) propagateInFlight(session *Session, msg *Message, command string) *PendingOperation {
	op, err := s.statusSvc.GetPendingOperation(session, msg.OpId)
	if err == nil && op != nil && op.OperationType == command {
		return op
	}
	recorded := ""
	if op != nil {
		recorded = op.OperationType
	}
	s.logger.WarnContext(s.sessionContext(session), LogBSSCIPropagateResponseUnmatched,
		logger.FieldBaseStation, session.BaseStationEUI,
		logger.FieldOpID, msg.OpId,
		logger.FieldCommand, msg.Command,
		logger.FieldOpType, recorded)
	return nil
}

// completePropagate sends the completion the service center owes an accepted
// propagate (BSSCI §5.8.3, §5.9.3); a failed write keeps the record, which a
// resumed session reissues.
func (s *Server) completePropagate(session *Session, opID int64, completeCommand, acceptedLog, sendFailedLog string) error {
	s.logger.InfoContext(s.safeCtx(), acceptedLog,
		logger.FieldBaseStation, session.BaseStationEUI,
		logger.FieldOpID, opID)
	if err := s.sendMessage(session, map[string]interface{}{"command": completeCommand, "opId": opID}); err != nil {
		s.logger.ErrorContext(s.safeCtx(), sendFailedLog,
			logger.FieldBaseStation, session.BaseStationEUI,
			logger.FieldOpID, opID,
			logger.FieldError, err)
		return err
	}
	return nil
}

// settleAttachPropagate settles an attach propagate after attPrpCmp. The
// station discarded the downlinks it held for the endpoint, so they return to
// pending, and the decision is recorded as propagated, before the answer is
// recorded: a step that fails leaves the endpoint unconfirmed and it is
// worked again, and both steps are bound to the propagate's time and so safe
// to repeat. Only a station of the owner's tenant may become the station the
// unheard endpoint's downlinks wait at. An answer for a decision that no
// longer stands confirms nothing, but the station now holds a key it must not
// hold, so a detach follows.
func (s *Server) settleAttachPropagate(session *Session, op *PendingOperation) {
	s.removeOperationRecord(session, op.OperationID)
	record, ok := propagateRecordOf(op.Metadata)
	if !ok {
		s.logger.WarnContext(s.safeCtx(), LogBSSCIMissingTenantInMetadata, logger.FieldOpID, op.OperationID)
		return
	}
	ownerCtx := pkgcontext.WithTenantID(s.safeCtx(), record.TenantID)
	s.synchronizeAgainWhileStateUnknown(ownerCtx, session)
	stands, err := s.propagatedAttachments.AttachmentStands(ownerCtx, record.TenantID, record.ID, record.DecidedAt)
	if err != nil {
		s.logger.WarnContext(ownerCtx, LogBSSCIFailedToCheckAttachmentStands, logger.FieldEpEui, record.EUI, logger.FieldError, err)
		s.propagateFailed(session)
		return
	}
	if !stands {
		s.holdUntilDetached(ownerCtx, session, record)
		return
	}
	if err := s.reclaimEndpointQueue(ownerCtx, session, record.TenantID, record.EUI, op.CreatedAt); err != nil {
		s.propagateFailed(session)
		return
	}
	var serving *uint64
	if session.ownedBy(record.TenantID) {
		station := session.BaseStationEUI
		serving = &station
	}
	if err := s.propagatedAttachments.MarkAttachmentPropagated(ownerCtx, record.TenantID, record.ID, record.DecidedAt, serving); err != nil {
		s.logger.WarnContext(ownerCtx, LogBSSCIFailedToMarkAttachmentPropagated,
			logger.FieldEpEui, record.EUI,
			logger.FieldOpID, op.OperationID,
			logger.FieldError, err)
		s.propagateFailed(session)
		return
	}
	s.confirmStationDecision(ownerCtx, session, record, models.DecisionAttached)
}

// settleDetachPropagate settles a detach propagate after detPrpCmp: the
// station's answer is recorded for the decision it carried.
func (s *Server) settleDetachPropagate(session *Session, op *PendingOperation) {
	s.removeOperationRecord(session, op.OperationID)
	record, ok := propagateRecordOf(op.Metadata)
	if !ok {
		return
	}
	ownerCtx := pkgcontext.WithTenantID(s.safeCtx(), record.TenantID)
	s.synchronizeAgainWhileStateUnknown(ownerCtx, session)
	if s.confirmStationDecision(ownerCtx, session, record, models.DecisionDetached) {
		return
	}
	s.forgetRemovedEndpoint(ownerCtx, session, record)
}

// removeOperationRecord removes a resolved operation's recovery record, so a
// repeated response finds nothing to act on.
func (s *Server) removeOperationRecord(session *Session, opID int64) {
	if err := s.pendingOps.remove(s.sessionContext(session), session, opID); err != nil {
		s.logger.ErrorContext(s.safeCtx(), LogBSSCIFailedToRemovePendingOperation,
			logger.FieldError, err,
			logger.FieldOpID, opID,
			logger.FieldSessionID, session.DbSessionID)
	}
}

// propagateRecordOf reads the endpoint, owner and decision a propagate
// recovery record carries; ok is false without the endpoint or its owner. The
// decision is nil for an attachment recorded before decisions were timed, and
// the setup and session are zero for a record written before they were kept,
// which no decision can match.
func propagateRecordOf(metadata map[string]interface{}) (PropagatedEndpoint, bool) {
	eui, hasEUI := parseMetadataEUI(metadata[models.EventDetailKeyEpEui])
	tenantID, hasTenant := getNumericField(metadata, metadataKeyTenantID)
	endpointID, hasID := getNumericField(metadata, metadataKeyEndpointID)
	setupNumber, _ := getNumericField(metadata, metadataKeySetupNumber)
	sessionNumber, _ := getNumericField(metadata, metadataKeySessionNumber)
	endpoint := PropagatedEndpoint{EUI: eui, TenantID: tenantID, ID: endpointID, SetupNumber: setupNumber, SessionNumber: sessionNumber}
	if !hasEUI || !hasTenant || tenantID <= 0 || (hasID && endpointID < 0) {
		return PropagatedEndpoint{}, false
	}
	if decidedAt, ok := getNumericField(metadata, metadataKeyAttachmentDecidedAt); ok {
		at := time.Unix(0, decidedAt).UTC()
		endpoint.DecidedAt = &at
	}
	return endpoint, true
}

// SendDetachPropagate sends one session an endpoint's detachment (BSSCI
// §5.9.1), waiting for the station's propagate turn at most
// propagateStationTimeout. ErrDetachSuperseded says that there was nothing to send.
func (s *Server) SendDetachPropagate(sessionID string, endpoint PropagatedEndpoint) error {
	ctx, cancel := context.WithTimeout(s.safeCtx(), propagateStationTimeout)
	defer cancel()
	return s.sendDetachPropagate(ctx, sessionID, endpoint)
}

// sendDetachPropagate writes the detPrp in the station's propagate turn only
// while no endpoint with the EUI is attached by a decision made after the one
// it carries, or by any decision when that is unknown, so it never follows a
// newer attPrp at the station. It is sent whether or not the endpoint is
// still stored, so a deleted endpoint's key is revoked at the station.
func (s *Server) sendDetachPropagate(ctx context.Context, sessionID string, endpoint PropagatedEndpoint) error {
	session, err := s.propagationSession(sessionID)
	if err != nil {
		return err
	}
	release, err := session.takePropagateTurn(ctx)
	if err != nil {
		return fmt.Errorf("%s: %w", ResolveErrorMessage(errPropagateTurnUnavailable), err)
	}
	defer release()

	stands, err := s.propagatedAttachments.DetachmentStands(ctx, endpoint.EUI, endpoint.DecidedAt)
	if err != nil {
		return fmt.Errorf("%s: %w", ResolveErrorMessage(errDetachmentStandingUnknown), err)
	}
	if !stands {
		s.logger.InfoContext(ctx, LogBSSCIDetachPropagateSuperseded,
			logger.FieldSessionID, sessionID,
			logger.FieldEpEui, endpoint.EUI)
		return ErrDetachSuperseded
	}

	// Durable order (BSSCI rev1 §5.2): allocate the ID, persist
	// the counter, persist the pending record, then write the frame. The
	// counter is never rolled back.
	opID, err := s.pendingOps.begin(s.sessionContext(session), session)
	if err != nil {
		return err
	}
	s.logger.InfoContext(s.safeCtx(), LogBSSCISendingDetachPropagate,
		logger.FieldSessionID, sessionID,
		logger.FieldEndpointEuiCamel, endpoint.EUI)

	message := map[string]interface{}{
		"command": mioty.CmdDetachPropagate,
		"opId":    opID,
		"epEui":   endpoint.EUI,
	}
	return s.persistAndSendPropagate(session, opID, mioty.CmdDetachPropagate, message, message, endpoint.EUI, propagateRecordMetadata(endpoint))
}

// propagateRejection carries the catalog references of one propagate kind's
// rejection.
type propagateRejection struct {
	// rejectedLog is logged when the base station rejects the propagate.
	rejectedLog string
	// failureErrToken is the error-catalog token of the error the rejection is
	// answered with.
	failureErrToken string
	// operationType is the snake_case token written to details["operation"]
	// (matches the filters of operation_status_queries.go).
	operationType string
	// eventType is the snake_case token written to SystemEvent.EventType.
	eventType string
	// titleFormat titles the failure at a station of the owner's tenant; it
	// takes the endpoint EUI and the station EUI.
	titleFormat string
	// foreignTitleFormat titles the failure at a station of another tenant;
	// it takes the endpoint EUI only.
	foreignTitleFormat string
}

var (
	attachPropagateRejection = propagateRejection{
		rejectedLog:        LogBSSCIAttachPropagateRejectedByBaseStation,
		failureErrToken:    errAttachPropagateFailed,
		operationType:      EventTypeAttachPropagateFailed,
		eventType:          EventTypeEndpointAttachFailed,
		titleFormat:        TitleAttachPropagateFailedForEndpointOnBS,
		foreignTitleFormat: TitleAttachPropagateFailedOnForeignStation,
	}
	detachPropagateRejection = propagateRejection{
		rejectedLog:        LogBSSCIDetachPropagateRejectedByBaseStation,
		failureErrToken:    errDetachPropagateFailed,
		operationType:      EventTypeDetachPropagateFailed,
		eventType:          EventTypeEndpointDetachFailed,
		titleFormat:        TitleDetachPropagateFailedForEndpointOnBS,
		foreignTitleFormat: TitleDetachPropagateFailedOnForeignStation,
	}
)

// rejectPropagate resolves a propagate the base station rejected with a
// non-zero result, an extension of attPrpRsp/detPrpRsp: the record is
// removed, the endpoint owner gets one event, and the station is answered
// with an error its errorAck completes (BSSCI §5.17). The session stays open.
func (s *Server) rejectPropagate(session *Session, op *PendingOperation, result int, kind propagateRejection) error {
	s.logger.ErrorContext(s.safeCtx(), kind.rejectedLog,
		logger.FieldBaseStation, session.BaseStationEUI,
		logger.FieldOpID, op.OperationID,
		logger.FieldResult, result)
	s.removeOperationRecord(session, op.OperationID)
	s.propagateFailed(session)
	s.recordPropagateRejection(session, op, result, kind)
	if err := s.sendError(session, op.OperationID, POSIX_EPROTO, ResolveErrorMessage(kind.failureErrToken)); err != nil {
		s.logger.ErrorContext(s.safeCtx(), LogBSSCIFailedToSendErrorMessageToBaseStation,
			logger.FieldError, err)
	}
	return nil
}

// recordPropagateRejection records a rejected propagate for the endpoint's
// owner only; a station of another tenant is not named to the owner, and a
// record without an owner records nothing.
func (s *Server) recordPropagateRejection(session *Session, op *PendingOperation, result int, kind propagateRejection) {
	ownerTenantID, hasOwner := getNumericField(op.Metadata, metadataKeyTenantID)
	if !hasOwner || ownerTenantID <= 0 {
		s.logger.WarnContext(s.safeCtx(), LogBSSCIMissingTenantInMetadata, logger.FieldOpID, op.OperationID)
		return
	}
	if record, ok := propagateRecordOf(op.Metadata); ok && !session.retry.firstRefusal(refusalKey(kind, record)) {
		return
	}
	ownerCtx, _ := s.endpointOwnerContext(ownerTenantID)
	s.events.recordPropagateFailure(ownerCtx, ownerTenantID, kind, propagateFailure{
		epEUI:          extractEndpointEUIFromMetadata(op.Metadata),
		bsEUI:          session.BaseStationEUI,
		opID:           op.OperationID,
		result:         result,
		foreignStation: !session.ownedBy(ownerTenantID),
	})
}
