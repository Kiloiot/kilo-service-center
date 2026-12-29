package grpc

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/grpcservices"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/applayer"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/audit"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	grpcerrors "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/pkg/clock"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

var storedAppKey = []byte{0xA1, 0xA2, 0xA3, 0xA4, 0xA5, 0xA6, 0xA7, 0xA8, 0xA9, 0xAA, 0xAB, 0xAC, 0xAD, 0xAE, 0xAF, 0xB0}

// keyedEndpointSvc holds one endpoint of the owner tenant with the given keys.
func keyedEndpointSvc(appKey []byte) *mockEndpointSvcIsolation {
	return &mockEndpointSvcIsolation{
		getByEUIFunc: func(_ context.Context, eui []byte, tenantID int64) (*models.EndPoint, error) {
			if tenantID != matrixOwnerTenant {
				return nil, storage.ErrNotFound
			}
			ep := &models.EndPoint{ID: 7, TenantID: tenantID, NwkSnKey: matrixNwkSnKey, AppKey: appKey}
			copy(ep.EUI[:], eui)
			return ep, nil
		},
		updateFunc: func(_ context.Context, ep *models.EndPoint) (*models.EndPoint, error) {
			stored := &models.EndpointSetup{EUI: ep.EUI, NwkSnKey: matrixNwkSnKey, AppKey: appKey}
			next := stored.With(models.EndpointSetupEdit{
				EUI: ep.EUI, PreAttach: ep.PreAttach, Bidi: ep.Bidi,
				NwkSnKey: ep.NwkSnKey, NwkSnKeyEdit: ep.NwkSnKeyEdit,
				AppKey: ep.AppKey, AppKeyEdit: ep.AppKeyEdit, AppKeyCheck: ep.AppKeyCheck,
			})
			ep.NwkSnKey, ep.AppKey = next.NwkSnKey, next.AppKey
			ep.NwkSnKeyOutcome, ep.AppKeyOutcome = next.NwkSnKeyOutcome, next.AppKeyOutcome
			return ep, nil
		},
	}
}

func keyOwnerCtx(tenantID int64) context.Context {
	return pkgcontext.WithUserID(testutil.TestContextWithTenant(tenantID), auditTestActor)
}

func TestEndpointReads_ReturnTheKeysMasked(t *testing.T) {
	svc := testCoreService(coreFields{endpointSvc: keyedEndpointSvc(storedAppKey), log: &mockLogger{}})

	ep, err := svc.GetEndPoint(keyOwnerCtx(matrixOwnerTenant), &pb.GetEndPointRequest{EpEui: matrixEndpointHex})

	require.NoError(t, err)
	assert.Empty(t, ep.GetNwkSnKey())
	assert.Empty(t, ep.GetAppKey())
	assert.True(t, ep.GetNwkSnKeySet(), "whether a key is set is known without its value")
	assert.True(t, ep.GetAppKeySet())

	unset := testCoreService(coreFields{endpointSvc: keyedEndpointSvc(nil), log: &mockLogger{}})
	ep, err = unset.GetEndPoint(keyOwnerCtx(matrixOwnerTenant), &pb.GetEndPointRequest{EpEui: matrixEndpointHex})
	require.NoError(t, err)
	assert.False(t, ep.GetAppKeySet())
}

func keyUpdate(sent *pb.EndPoint, paths ...string) *pb.UpdateEndPointRequest {
	sent.EpEui = matrixEndpointHex
	return &pb.UpdateEndPointRequest{Endpoint: sent, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths}}
}

func clearKeys(keys ...pb.EndpointKey) *pb.UpdateEndPointRequest {
	return &pb.UpdateEndPointRequest{Endpoint: &pb.EndPoint{EpEui: matrixEndpointHex}, ClearKeys: keys}
}

func keysRemovedEvents(events []audit.Event) []audit.Event {
	var removed []audit.Event
	for _, ev := range events {
		if ev.EventType == models.EventTypeEndpointKeysRemoved {
			removed = append(removed, ev)
		}
	}
	return removed
}

func TestUpdateEndPoint_RecordsWhoRemovedAStoredKey(t *testing.T) {
	recorder, capture := productionRecorder(t)
	svc := testCoreService(coreFields{endpointSvc: keyedEndpointSvc(storedAppKey), audit: recorder, log: &mockLogger{}})

	ep, err := svc.UpdateEndPoint(keyOwnerCtx(matrixOwnerTenant), clearKeys(pb.EndpointKey_ENDPOINT_KEY_APP_KEY))

	require.NoError(t, err)
	assert.False(t, ep.GetAppKeySet())
	assert.True(t, ep.GetNwkSnKeySet())
	removed := keysRemovedEvents(capture.events)
	require.Len(t, removed, 1)
	event := removed[0]
	assert.Equal(t, models.EventCategoryAudit, event.Category, "readable by administrators only")
	assert.Equal(t, auditTestActor, event.UserID, "the event names who removed the key")
	assert.Equal(t, matrixEndpointHex, event.Details[models.EventDetailKeyEpEui])
	assert.Equal(t, []string{fieldMaskAppKey}, event.Details[models.EventDetailKeyRemovedKeys])
	serialized := fmt.Sprintf("%v %s", event.Details, event.Description)
	assert.NotContains(t, serialized, fmt.Sprintf("%x", storedAppKey), "a removed key never enters the event")
	assert.NotContains(t, serialized, fmt.Sprintf("%v", storedAppKey))
}

func TestUpdateEndPoint_RecordsNoRemovalWhenNoStoredKeyIsCleared(t *testing.T) {
	replacement := []byte{0xC1, 0xC2, 0xC3, 0xC4, 0xC5, 0xC6, 0xC7, 0xC8, 0xC9, 0xCA, 0xCB, 0xCC, 0xCD, 0xCE, 0xCF, 0xD0}
	cases := []struct {
		name   string
		stored []byte
		req    *pb.UpdateEndPointRequest
	}{
		{"application key replaced", storedAppKey, keyUpdate(&pb.EndPoint{AppKey: replacement}, fieldMaskAppKey)},
		{"network key replaced", storedAppKey, keyUpdate(&pb.EndPoint{NwkSnKey: replacement}, fieldMaskNwkSnKey)},
		{"no application key to clear", nil, clearKeys(pb.EndpointKey_ENDPOINT_KEY_APP_KEY)},
		{"an empty application key", storedAppKey, keyUpdate(&pb.EndPoint{}, fieldMaskAppKey)},
		{"keys untouched", storedAppKey, keyUpdate(&pb.EndPoint{Name: "renamed"}, fieldMaskName)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder, capture := productionRecorder(t)
			svc := testCoreService(coreFields{endpointSvc: keyedEndpointSvc(tc.stored), audit: recorder, log: &mockLogger{}})

			_, err := svc.UpdateEndPoint(keyOwnerCtx(matrixOwnerTenant), tc.req)

			require.NoError(t, err)
			assert.Empty(t, keysRemovedEvents(capture.events))
		})
	}
}

func TestUpdateEndPoint_RefusesAnImpossibleKeyRemoval(t *testing.T) {
	recorder, capture := productionRecorder(t)
	svc := testCoreService(coreFields{endpointSvc: keyedEndpointSvc(storedAppKey), audit: recorder, log: &mockLogger{}})

	replaceAndClear := keyUpdate(&pb.EndPoint{AppKey: matrixNwkSnKey}, fieldMaskAppKey)
	replaceAndClear.ClearKeys = []pb.EndpointKey{pb.EndpointKey_ENDPOINT_KEY_APP_KEY}
	for name, req := range map[string]*pb.UpdateEndPointRequest{
		"empty network key":               keyUpdate(&pb.EndPoint{}, fieldMaskNwkSnKey),
		"network key to clear":            clearKeys(pb.EndpointKey_ENDPOINT_KEY_NWK_SN_KEY),
		"an unknown key to clear":         clearKeys(pb.EndpointKey_ENDPOINT_KEY_UNSPECIFIED),
		"one key set and cleared at once": replaceAndClear,
	} {
		_, err := svc.UpdateEndPoint(keyOwnerCtx(matrixOwnerTenant), req)
		assert.Equal(t, codes.InvalidArgument, status.Code(err), name)
	}
	assert.Empty(t, capture.events)
}

// failingEventStore refuses every event write, as an unavailable database does.
type failingEventStore struct{}

func (failingEventStore) CreateEvent(context.Context, *models.SystemEvent) error {
	return errAuditStore
}

// storeBackedRecorder records through the production emitter into store, logging to log.
func storeBackedRecorder(t *testing.T, store audit.EventWriter, log logger.Logger) *audit.Recorder {
	t.Helper()
	emitter, err := audit.NewEmitter(store, clock.SystemClock{})
	require.NoError(t, err)
	recorder, err := audit.NewRecorder(emitter, log, discardDrops{})
	require.NoError(t, err)
	return recorder
}

func TestEndpointMaskedRead_DoesNotNeedTheAuditStore(t *testing.T) {
	recorder := storeBackedRecorder(t, failingEventStore{}, logger.NewNop())
	svc := testCoreService(coreFields{endpointSvc: keyedEndpointSvc(storedAppKey), audit: recorder, log: &mockLogger{}})

	ep, err := svc.GetEndPoint(keyOwnerCtx(matrixOwnerTenant), &pb.GetEndPointRequest{EpEui: matrixEndpointHex})

	require.NoError(t, err, "an ordinary read reveals nothing, so it records nothing")
	assert.Empty(t, ep.GetNwkSnKey())
	assert.Empty(t, ep.GetAppKey())
	assert.True(t, ep.GetNwkSnKeySet())
}

type fixedUse struct{ use blueprint.KeyUse }

func (f fixedUse) KeyUseOf(context.Context, *models.EndPoint) (blueprint.KeyUse, error) {
	return f.use, nil
}

func TestUpdateEndPoint_ATypedApplicationKeyCarriesItsCheckValue(t *testing.T) {
	endpoints := keyedEndpointSvc(nil)
	var saved *models.EndPoint
	endpoints.updateFunc = func(_ context.Context, ep *models.EndPoint) (*models.EndPoint, error) {
		saved = ep
		return ep, nil
	}
	svc := testCoreService(coreFields{endpointSvc: endpoints, log: &mockLogger{}})

	_, err := svc.UpdateEndPoint(keyOwnerCtx(matrixOwnerTenant), keyUpdate(&pb.EndPoint{AppKey: storedAppKey}, fieldMaskAppKey))

	require.NoError(t, err)
	assert.Equal(t, models.KeyReplaced, saved.AppKeyEdit)
	assert.Equal(t, applayer.KeyCheckValue(storedAppKey), saved.AppKeyCheck, "the save decides under its lock whether the key is the one in force")
}

func TestUpdateEndPoint_RefusesOneKeyForARollingAndAFixedFormatOnTheNewRules(t *testing.T) {
	for name, tt := range map[string]struct {
		rules  models.RulesStatus
		use    blueprint.KeyUse
		refuse bool
	}{
		"new rules, both":      {models.RulesActive, blueprint.KeyUse{Known: true, Rolling: true, Fixed: true}, true},
		"new rules, rolling":   {models.RulesActive, blueprint.KeyUse{Known: true, Rolling: true}, false},
		"previous rules, both": {models.RulesPrevious, blueprint.KeyUse{Rolling: true, Fixed: true}, false},
	} {
		t.Run(name, func(t *testing.T) {
			endpoints := &mockEndpointSvcIsolation{
				getByEUIFunc: func(_ context.Context, eui []byte, tenantID int64) (*models.EndPoint, error) {
					ep := &models.EndPoint{ID: 7, TenantID: tenantID, RulesStatus: tt.rules}
					copy(ep.EUI[:], eui)
					return ep, nil
				},
				updateFunc: func(_ context.Context, ep *models.EndPoint) (*models.EndPoint, error) { return ep, nil },
			}
			svc := testCoreService(coreFields{endpointSvc: grpcservices.GuardEndpointKeyUse(endpoints, fixedUse{use: tt.use}), log: &mockLogger{}})

			_, err := svc.UpdateEndPoint(keyOwnerCtx(matrixOwnerTenant), keyUpdate(&pb.EndPoint{Name: "renamed"}, fieldMaskName))

			if tt.refuse {
				assert.Equal(t, codes.FailedPrecondition, status.Code(err))
				assert.Contains(t, err.Error(), grpcerrors.ResolveErrorMessage(grpcerrors.ErrTokenRollingAndFixedKey))
				return
			}
			require.NoError(t, err)
		})
	}
}

func updateEvents(events []audit.Event) []audit.Event {
	var updated []audit.Event
	for _, ev := range events {
		if ev.EventType == models.EventTypeEndpointUpdated {
			updated = append(updated, ev)
		}
	}
	return updated
}

func TestUpdateEndPoint_LogsTheNamesOfReplacedKeysAndNothingElse(t *testing.T) {
	replacement := []byte{0xC1, 0xC2, 0xC3, 0xC4, 0xC5, 0xC6, 0xC7, 0xC8, 0xC9, 0xCA, 0xCB, 0xCC, 0xCD, 0xCE, 0xCF, 0xD0}
	cases := map[string]struct {
		req     *pb.UpdateEndPointRequest
		changed []string
	}{
		"application key replaced": {keyUpdate(&pb.EndPoint{AppKey: replacement}, fieldMaskAppKey), []string{fieldMaskAppKey}},
		"network key replaced":     {keyUpdate(&pb.EndPoint{NwkSnKey: replacement}, fieldMaskNwkSnKey), []string{fieldMaskNwkSnKey}},
		"an identical key":         {keyUpdate(&pb.EndPoint{AppKey: storedAppKey}, fieldMaskAppKey), nil},
		"a rename":                 {keyUpdate(&pb.EndPoint{Name: "renamed"}, fieldMaskName), nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			recorder, capture := productionRecorder(t)
			svc := testCoreService(coreFields{endpointSvc: keyedEndpointSvc(storedAppKey), audit: recorder, log: &mockLogger{}})

			_, err := svc.UpdateEndPoint(keyOwnerCtx(matrixOwnerTenant), tc.req)

			require.NoError(t, err)
			updated := updateEvents(capture.events)
			require.Len(t, updated, 1)
			if tc.changed == nil {
				assert.NotContains(t, updated[0].Details, models.EventDetailKeyChangedKeys)
			} else {
				assert.Equal(t, tc.changed, updated[0].Details[models.EventDetailKeyChangedKeys])
			}
			serialized := fmt.Sprintf("%v %s", updated[0].Details, updated[0].Description)
			assert.NotContains(t, serialized, fmt.Sprintf("%x", replacement), "a key never enters the event")
			assert.NotContains(t, serialized, fmt.Sprintf("%x", storedAppKey))
		})
	}
}
