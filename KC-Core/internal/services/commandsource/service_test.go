package commandsource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const (
	testTenant   = int64(7)
	testEndpoint = int64(42)
	testCenter   = uint64(0x70b3d59cd0000001)
)

var testEUI = models.EUI{0x70, 0xB3, 0xD5, 0x67, 0x70, 0, 0, 1}

type fakeEndpoints struct{}

func (fakeEndpoints) GetByEUI(_ context.Context, tenantID int64, _ []byte) (*models.EndPoint, error) {
	if tenantID != testTenant {
		return nil, storage.ErrNotFound
	}
	return &models.EndPoint{ID: testEndpoint}, nil
}

type recordingStore struct {
	decided []models.CommandSourceDecision
}

func (r *recordingStore) Decide(_ context.Context, decision models.CommandSourceDecision) (*models.CommandSource, error) {
	r.decided = append(r.decided, decision)
	return &models.CommandSource{Type: decision.Type, Revision: 1}, nil
}

func newTestService(t *testing.T, store Store) *Service {
	t.Helper()
	service, err := NewService(fakeEndpoints{}, store)
	require.NoError(t, err)
	return service
}

func TestSet_RecordsTheDecisionForTheEndpointOfTheTenant(t *testing.T) {
	store := &recordingStore{}
	lastUsed := uint32(9)

	_, err := newTestService(t, store).Set(testutil.TestContext(), testTenant, testEUI,
		Request{Type: models.SourceApplicationCenter, ACEUI: testCenter, LastUsedNumber: &lastUsed})

	require.NoError(t, err)
	require.Len(t, store.decided, 1)
	assert.Equal(t, testEndpoint, store.decided[0].EndpointID)
	assert.Equal(t, testTenant, store.decided[0].TenantID)
	assert.Len(t, store.decided[0].ACEUI, 8)
	assert.Equal(t, &lastUsed, store.decided[0].LastUsedNumber)
}

func TestSet_RefusesADecisionThatNamesNoSensibleSource(t *testing.T) {
	for name, request := range map[string]Request{
		"no source":                    {},
		"a center without its EUI":     {Type: models.SourceApplicationCenter},
		"KiloCenter with a center EUI": {Type: models.SourceKiloCenter, ACEUI: testCenter},
	} {
		store := &recordingStore{}
		_, err := newTestService(t, store).Set(testutil.TestContext(), testTenant, testEUI, request)
		assert.ErrorIs(t, err, ErrInvalidSource, name)
		assert.Empty(t, store.decided, name)
	}
}

func TestSet_AnotherTenantsEndpointIsNotFound(t *testing.T) {
	store := &recordingStore{}

	_, err := newTestService(t, store).Set(testutil.TestContext(), testTenant+1, testEUI, Request{Type: models.SourceKiloCenter})

	assert.ErrorIs(t, err, storage.ErrNotFound)
	assert.Empty(t, store.decided)
}

func TestNewService_NeedsEveryDependency(t *testing.T) {
	_, err := NewService(nil, &recordingStore{})
	assert.Error(t, err)
	_, err = NewService(fakeEndpoints{}, nil)
	assert.Error(t, err)
}
