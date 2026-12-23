package blueprint

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/applayer"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// ApplicationSessionKeys resolves the application session key of an
// endpoint's uplink (AL 1.1.0 §3.1, §3.2). A key it cannot resolve for a
// reason of the endpoint's own is refused with a *blueprint.DecodeError.
type ApplicationSessionKeys interface {
	ApplicationSession(ctx context.Context, uplink *blueprint.Uplink, forwardSecret bool) (*blueprint.ApplicationSession, error)
}

// ApplicationPacketCounters keeps the last application packet counter accepted from each endpoint (AL 1.1.0 §3.5).
type ApplicationPacketCounters interface {
	Get(ctx context.Context, tenantID, endpointID int64) (*models.ApplicationPacketCounter, error)
	Advance(ctx context.Context, counter *models.ApplicationPacketCounter) (bool, error)
}

// ApplicationLayer is what the decoder opens protected payloads with.
type ApplicationLayer struct {
	Keys     ApplicationSessionKeys
	Counters ApplicationPacketCounters
	// DuplicateWindow is how far apart the receptions of one telegram can be.
	DuplicateWindow time.Duration
}

// payloadOpener recovers the application data of one cryptography mode (AL 1.1.0 §3.6).
type payloadOpener interface {
	open(ctx context.Context, uplink *blueprint.Uplink, payload []byte) ([]byte, error)
}

// newPayloadOpeners registers the opener of every cryptography mode of AL 1.1.0 Table 19.
func newPayloadOpeners(layer ApplicationLayer) map[blueprint.CryptoMode]payloadOpener {
	static := sessionKeys{keys: layer.Keys}
	forward := sessionKeys{keys: layer.Keys, forwardSecret: true}
	counted := func(keys sessionKeys) countedPayload {
		return countedPayload{keys: keys, counters: layer.Counters, window: layer.DuplicateWindow}
	}
	return map[blueprint.CryptoMode]payloadOpener{
		blueprint.CryptoModeNone:               plaintextPayload{},
		blueprint.CryptoModeConfidentiality:    confidentialPayload{keys: static},
		blueprint.CryptoModeAuthenticity:       signedPayload{keys: static},
		blueprint.CryptoModeConfidentialityPFS: confidentialPayload{keys: forward},
		blueprint.CryptoModeAuthenticityPFS:    signedPayload{keys: forward},
		blueprint.CryptoModeAgnosticity:        counted(static),
		blueprint.CryptoModeAgnosticityPFS:     counted(forward),
	}
}

// sessionKeys resolves the session key of one key derivation: the static one of §3.1 or the forward secret one of §3.2.
type sessionKeys struct {
	keys          ApplicationSessionKeys
	forwardSecret bool
}

func (k sessionKeys) session(ctx context.Context, uplink *blueprint.Uplink) (*blueprint.ApplicationSession, error) {
	if uplink == nil {
		return nil, &blueprint.DecodeError{Token: blueprint.ErrApplicationKeyMissing, Detail: detailNoEndpoint}
	}
	session, err := k.keys.ApplicationSession(ctx, uplink, k.forwardSecret)
	if err != nil {
		return nil, unavailable(err)
	}
	return session, nil
}

// plaintextPayload is the application data itself (Figure 10).
type plaintextPayload struct{}

func (plaintextPayload) open(_ context.Context, _ *blueprint.Uplink, payload []byte) ([]byte, error) {
	return payload, nil
}

// confidentialPayload is the application data ciphertext (Figure 11).
type confidentialPayload struct {
	keys sessionKeys
}

func (o confidentialPayload) open(ctx context.Context, uplink *blueprint.Uplink, payload []byte) ([]byte, error) {
	session, err := o.keys.session(ctx, uplink)
	if err != nil {
		return nil, err
	}
	return applayer.CryptUplink(session.Key, uplink.EpEUI, uplink.PacketCnt, payload)
}

// signedPayload is the application data ciphertext and its application signature (Figure 12).
type signedPayload struct {
	keys sessionKeys
}

func (o signedPayload) open(ctx context.Context, uplink *blueprint.Uplink, payload []byte) ([]byte, error) {
	ciphertext, signature, err := applayer.SplitSigned(payload)
	if err != nil {
		return nil, refusal(err)
	}
	session, err := o.keys.session(ctx, uplink)
	if err != nil {
		return nil, err
	}
	if err := applayer.VerifyUplink(session.Key, uplink.EpEUI, uplink.PacketCnt, signature, ciphertext); err != nil {
		return nil, refusal(err)
	}
	return applayer.CryptUplink(session.Key, uplink.EpEUI, uplink.PacketCnt, ciphertext)
}

// countedPayload is the application packet counter, the application data
// ciphertext and its application signature (Figure 13); a counter is accepted
// once, apart from the receptions of its telegram at other base stations.
type countedPayload struct {
	keys     sessionKeys
	counters ApplicationPacketCounters
	window   time.Duration
}

func (o countedPayload) open(ctx context.Context, uplink *blueprint.Uplink, payload []byte) ([]byte, error) {
	fields, err := applayer.SplitCounted(payload)
	if err != nil {
		return nil, refusal(err)
	}
	session, err := o.keys.session(ctx, uplink)
	if err != nil {
		return nil, err
	}
	counter, err := o.accept(ctx, uplink, session, fields)
	if err != nil {
		return nil, err
	}
	return applayer.CryptUplink(session.Key, uplink.EpEUI, counter, fields.Ciphertext)
}

func (o countedPayload) accept(
	ctx context.Context, uplink *blueprint.Uplink, session *blueprint.ApplicationSession, fields applayer.CountedPayload,
) (uint32, error) {
	last, err := o.last(ctx, uplink, session)
	if err != nil {
		return 0, err
	}
	transmitted := fields.TransmittedCounter()
	if last == nil {
		counter := applayer.FirstCounter(transmitted)
		if err := verifyCounted(session, uplink, counter, fields); err != nil {
			return 0, err
		}
		return o.advance(ctx, uplink, session, counter)
	}
	if next, ok := applayer.NextCounter(last.AppPacketCnt, transmitted); ok && verifyCounted(session, uplink, next, fields) == nil {
		return o.advance(ctx, uplink, session, next)
	}
	previous, ok := applayer.PreviousCounter(last.AppPacketCnt, transmitted)
	if !ok || verifyCounted(session, uplink, previous, fields) != nil {
		return 0, &blueprint.DecodeError{Token: blueprint.ErrApplicationSignatureMismatch, Detail: detailCountedSignature}
	}
	if o.sameTelegram(last, previous, uplink) {
		return previous, nil
	}
	return 0, notAdvanced(previous, last.AppPacketCnt)
}

// advance records counter; a concurrent reception may have recorded it first.
func (o countedPayload) advance(
	ctx context.Context, uplink *blueprint.Uplink, session *blueprint.ApplicationSession, counter uint32,
) (uint32, error) {
	advanced, err := o.counters.Advance(ctx, &models.ApplicationPacketCounter{
		EndpointID: uplink.EndpointID, TenantID: uplink.TenantID, AppKeyCheck: session.AppKeyCheck,
		AppPacketCnt: counter, PacketCnt: uplink.PacketCnt, RxTime: uplink.RxTime,
	})
	if err != nil {
		return 0, unavailable(err)
	}
	if advanced {
		return counter, nil
	}
	stored, err := o.last(ctx, uplink, session)
	if err != nil {
		return 0, err
	}
	if stored != nil && o.sameTelegram(stored, counter, uplink) {
		return counter, nil
	}
	return 0, &blueprint.DecodeError{
		Token:  blueprint.ErrApplicationCounterReplayed,
		Detail: fmt.Sprintf(errFmtCounterRecorded, counter),
	}
}

// last is the counter recorded under the session's application key, nil before the first one.
func (o countedPayload) last(
	ctx context.Context, uplink *blueprint.Uplink, session *blueprint.ApplicationSession,
) (*models.ApplicationPacketCounter, error) {
	stored, err := o.counters.Get(ctx, uplink.TenantID, uplink.EndpointID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, unavailable(err)
	}
	if !bytes.Equal(stored.AppKeyCheck, session.AppKeyCheck) {
		return nil, nil
	}
	return stored, nil
}

// sameTelegram tells another reception of the telegram that carried the recorded counter, as the uplink store does.
func (o countedPayload) sameTelegram(stored *models.ApplicationPacketCounter, counter uint32, uplink *blueprint.Uplink) bool {
	spread := stored.RxTime - uplink.RxTime
	if spread < 0 {
		spread = -spread
	}
	return stored.AppPacketCnt == counter && stored.PacketCnt == uplink.PacketCnt && spread <= o.window.Nanoseconds()
}

func verifyCounted(session *blueprint.ApplicationSession, uplink *blueprint.Uplink, counter uint32, fields applayer.CountedPayload) error {
	return refusal(applayer.VerifyUplink(session.Key, uplink.EpEUI, counter, fields.Signature, fields.Counter, fields.Ciphertext))
}

func notAdvanced(counter, last uint32) error {
	return &blueprint.DecodeError{
		Token:  blueprint.ErrApplicationCounterReplayed,
		Detail: fmt.Sprintf(errFmtCounterNotAdvanced, counter, last),
	}
}

// refusal names the application layer refusals with their tokens.
func refusal(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, applayer.ErrPayloadTooShort):
		return &blueprint.DecodeError{Token: blueprint.ErrPayloadTooShort, Detail: err.Error()}
	case errors.Is(err, applayer.ErrSignatureMismatch):
		return &blueprint.DecodeError{Token: blueprint.ErrApplicationSignatureMismatch, Detail: err.Error()}
	}
	return err
}

// unavailable marks a failure to read or record application layer state, which is no verdict on the payload.
func unavailable(err error) error {
	var refused *blueprint.DecodeError
	if errors.As(err, &refused) {
		return err
	}
	return fmt.Errorf("%w: %w", errApplicationLayerUnavailable, err)
}
