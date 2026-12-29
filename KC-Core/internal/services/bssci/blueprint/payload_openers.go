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

// ApplicationPacketCounters keeps the last network and application packet counter accepted from each endpoint (AL 1.1.0 §3.3, §3.5).
type ApplicationPacketCounters interface {
	Get(ctx context.Context, tenantID, endpointID int64, kind models.PacketCounterKind) (*models.ApplicationPacketCounter, error)
	Advance(ctx context.Context, counter *models.ApplicationPacketCounter) (bool, error)
}

// HeardPacketNumbers tells when a packet number was first heard from an endpoint in its present session.
type HeardPacketNumbers interface {
	FirstHeard(ctx context.Context, ownerTenantID, endpointID int64, packetCnt uint32) (*models.HeardPacketNumber, error)
}

// ApplicationLayer is what the decoder opens protected payloads with.
type ApplicationLayer struct {
	Keys     ApplicationSessionKeys
	Counters ApplicationPacketCounters
	Heard    HeardPacketNumbers
	// DuplicateWindow is how far apart the receptions of one telegram can be.
	DuplicateWindow time.Duration
}

// payloadOpener recovers the application data of one cryptography mode (AL 1.1.0 §3.6).
type payloadOpener interface {
	open(ctx context.Context, uplink *blueprint.Uplink, payload []byte) ([]byte, error)
}

// newPayloadOpeners builds the opener of every registered cryptography mode from its description.
func newPayloadOpeners(layer ApplicationLayer) map[blueprint.CryptoMode]payloadOpener {
	static := sessionKeys{keys: layer.Keys}
	forward := sessionKeys{keys: layer.Keys, forwardSecret: true}
	ledger := func(kind models.PacketCounterKind, boundTo func(*blueprint.ApplicationSession) []byte) counterLedger {
		return counterLedger{counters: layer.Counters, window: layer.DuplicateWindow, kind: kind, boundTo: boundTo}
	}
	networkCounted := func(keys sessionKeys) networkCountedPayload {
		return networkCountedPayload{keys: keys, ledger: ledger(models.PacketCounterNetwork, sessionKeyCheck)}
	}
	counted := func(keys sessionKeys) countedPayload {
		return countedPayload{keys: keys, ledger: ledger(models.PacketCounterApplication, applicationKeyCheck)}
	}
	openers := make(map[blueprint.CryptoMode]payloadOpener)
	for _, mode := range blueprint.CryptoModes() {
		keys := static
		if mode.ForwardSecret {
			keys = forward
		}
		switch {
		case mode.Counter == blueprint.CounterApplication:
			openers[mode.Mode] = counted(keys)
		case mode.Authenticated:
			openers[mode.Mode] = networkCounted(keys)
		case mode.Encrypted:
			openers[mode.Mode] = confidentialPayload{keys: keys, heard: layer.Heard, window: layer.DuplicateWindow}
		default:
			openers[mode.Mode] = plaintextPayload{}
		}
	}
	return openers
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

// confidentialPayload is the application data ciphertext (Figure 11). Nothing
// signs its packet counter, so only a number heard before is refused (AL 1.1.0
// §3.3): a wrong number must not shut out the lower ones that follow.
type confidentialPayload struct {
	keys  sessionKeys
	heard HeardPacketNumbers
	// window is how far apart the receptions of one telegram can be.
	window time.Duration
}

func (o confidentialPayload) open(ctx context.Context, uplink *blueprint.Uplink, payload []byte) ([]byte, error) {
	session, err := o.keys.session(ctx, uplink)
	if err != nil {
		return nil, err
	}
	if err := o.refuseRepeat(ctx, uplink); err != nil {
		return nil, err
	}
	return applayer.CryptUplink(session.Key, uplink.EpEUI, uplink.PacketCnt, payload)
}

func (o confidentialPayload) refuseRepeat(ctx context.Context, uplink *blueprint.Uplink) error {
	first, err := o.heard.FirstHeard(ctx, uplink.TenantID, uplink.EndpointID, uplink.PacketCnt)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	if err != nil {
		return unavailable(err)
	}
	if !first.Repeat && spread(first.RxTime, uplink.RxTime) <= spread(o.window.Nanoseconds(), 0) {
		return nil
	}
	return &blueprint.DecodeError{Token: blueprint.ErrNetworkCounterReused, Detail: fmt.Sprintf(errFmtCounterRecorded, uplink.PacketCnt)}
}

// networkCountedPayload opens the payload of a mode whose signature covers
// the network packet counter and accepts that counter once (AL 1.1.0 §3.3),
// apart from the receptions of its telegram at other base stations. The
// signature is verified before the counter is recorded.
type networkCountedPayload struct {
	keys   sessionKeys
	signed signedPayload
	ledger counterLedger
}

func (o networkCountedPayload) open(ctx context.Context, uplink *blueprint.Uplink, payload []byte) ([]byte, error) {
	session, err := o.keys.session(ctx, uplink)
	if err != nil {
		return nil, err
	}
	data, err := o.signed.openWith(session, uplink, payload)
	if err != nil {
		return nil, err
	}
	if err := o.ledger.accept(ctx, uplink, session, uplink.PacketCnt, blueprint.ErrNetworkCounterReused); err != nil {
		return nil, err
	}
	return data, nil
}

// signedPayload is the application data ciphertext and its application signature (Figure 12).
type signedPayload struct{}

func (signedPayload) openWith(session *blueprint.ApplicationSession, uplink *blueprint.Uplink, payload []byte) ([]byte, error) {
	ciphertext, signature, err := applayer.SplitSigned(payload)
	if err != nil {
		return nil, refusal(err)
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
	keys   sessionKeys
	ledger counterLedger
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
	last, err := o.ledger.last(ctx, uplink, session)
	if err != nil {
		return 0, err
	}
	transmitted := fields.TransmittedCounter()
	if last == nil {
		counter := applayer.FirstCounter(transmitted)
		if err := verifyCounted(session, uplink, counter, fields); err != nil {
			return 0, err
		}
		return counter, o.ledger.advance(ctx, uplink, session, counter, blueprint.ErrApplicationCounterReplayed)
	}
	if next, ok := applayer.NextCounter(last.Counter, transmitted); ok && verifyCounted(session, uplink, next, fields) == nil {
		return next, o.ledger.advance(ctx, uplink, session, next, blueprint.ErrApplicationCounterReplayed)
	}
	previous, ok := applayer.PreviousCounter(last.Counter, transmitted)
	if !ok || verifyCounted(session, uplink, previous, fields) != nil {
		return 0, &blueprint.DecodeError{Token: blueprint.ErrApplicationSignatureMismatch, Detail: detailCountedSignature}
	}
	if o.ledger.sameTelegram(last, previous, uplink) {
		return previous, nil
	}
	return 0, notAdvanced(blueprint.ErrApplicationCounterReplayed, previous, last.Counter)
}

// counterLedger decides whether a telegram's counter is fresh: it keeps the
// last counter of one kind accepted under the endpoint's application key.
type counterLedger struct {
	counters ApplicationPacketCounters
	// window is how far apart the receptions of one telegram can be.
	window time.Duration
	kind   models.PacketCounterKind
	// boundTo names the key a count belongs to; another key starts a new count.
	boundTo func(*blueprint.ApplicationSession) []byte
}

func applicationKeyCheck(session *blueprint.ApplicationSession) []byte { return session.AppKeyCheck }

func sessionKeyCheck(session *blueprint.ApplicationSession) []byte { return session.SessionKeyCheck }

// accept takes counter when it is above the last one or belongs to the telegram that carried it, and refuses it with token otherwise.
func (l counterLedger) accept(
	ctx context.Context, uplink *blueprint.Uplink, session *blueprint.ApplicationSession, counter uint32, token string,
) error {
	last, err := l.last(ctx, uplink, session)
	if err != nil {
		return err
	}
	if last == nil {
		return l.advance(ctx, uplink, session, counter, token)
	}
	if last.Counter < counter {
		return l.advance(ctx, uplink, session, counter, token)
	}
	if l.sameTelegram(last, counter, uplink) {
		return nil
	}
	return notAdvanced(token, counter, last.Counter)
}

// advance records counter; a concurrent reception may have recorded it first.
func (l counterLedger) advance(
	ctx context.Context, uplink *blueprint.Uplink, session *blueprint.ApplicationSession, counter uint32, token string,
) error {
	advanced, err := l.counters.Advance(ctx, &models.ApplicationPacketCounter{
		EndpointID: uplink.EndpointID, TenantID: uplink.TenantID, Kind: l.kind, KeyCheck: l.boundTo(session),
		Counter: counter, PacketCnt: uplink.PacketCnt, RxTime: uplink.RxTime,
	})
	if err != nil {
		return unavailable(err)
	}
	if advanced {
		return nil
	}
	stored, err := l.last(ctx, uplink, session)
	if err != nil {
		return err
	}
	if stored != nil && l.sameTelegram(stored, counter, uplink) {
		return nil
	}
	return &blueprint.DecodeError{Token: token, Detail: fmt.Sprintf(errFmtCounterRecorded, counter)}
}

// last is the counter recorded under the session's application key, nil before the first one.
func (l counterLedger) last(
	ctx context.Context, uplink *blueprint.Uplink, session *blueprint.ApplicationSession,
) (*models.ApplicationPacketCounter, error) {
	stored, err := l.counters.Get(ctx, uplink.TenantID, uplink.EndpointID, l.kind)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, unavailable(err)
	}
	if !bytes.Equal(stored.KeyCheck, l.boundTo(session)) {
		return nil, nil
	}
	return stored, nil
}

// sameTelegram tells another reception of the telegram that carried the recorded counter, as the uplink store does.
func (l counterLedger) sameTelegram(stored *models.ApplicationPacketCounter, counter uint32, uplink *blueprint.Uplink) bool {
	if l.window <= 0 {
		return false
	}
	return stored.Counter == counter && stored.PacketCnt == uplink.PacketCnt &&
		spread(stored.RxTime, uplink.RxTime) <= spread(l.window.Nanoseconds(), 0)
}

// spread is the distance of two times; a station reports the time, so it may be any value.
func spread(a, b int64) uint64 {
	return uint64(max(a, b)) - uint64(min(a, b)) //nolint:gosec // G115: the difference of two int64 always fits a uint64
}

func verifyCounted(session *blueprint.ApplicationSession, uplink *blueprint.Uplink, counter uint32, fields applayer.CountedPayload) error {
	return refusal(applayer.VerifyUplink(session.Key, uplink.EpEUI, counter, fields.Signature, fields.Counter, fields.Ciphertext))
}

func notAdvanced(token string, counter, last uint32) error {
	return &blueprint.DecodeError{Token: token, Detail: fmt.Sprintf(errFmtCounterNotAdvanced, counter, last)}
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
