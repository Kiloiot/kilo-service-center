package grpcservices

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

type fixedKeyUse struct{ use blueprint.KeyUse }

func (f fixedKeyUse) KeyUseOf(context.Context, *models.EndPoint) (blueprint.KeyUse, error) {
	return f.use, nil
}

type attachedStub struct {
	EndpointAttachmentService
	stored int
}

func (a *attachedStub) CreateAttached(_ context.Context, ep *models.EndPoint) (*models.EndPoint, error) {
	a.stored++
	return ep, nil
}

func TestKeyUseGuard_EverySaveRouteRefusesOneKeyForARollingAndAFixedFormat(t *testing.T) {
	mixed := fixedKeyUse{use: blueprint.KeyUse{Known: true, Rolling: true, Fixed: true}}
	newRules := &models.EndPoint{RulesStatus: models.RulesActive}
	oldRules := &models.EndPoint{RulesStatus: models.RulesPrevious}
	ctx := testutil.TestContext()

	routes := map[string]func(EndpointService, *models.EndPoint) error{
		"create": func(s EndpointService, ep *models.EndPoint) error { _, err := s.Create(ctx, ep); return err },
		"create with status": func(s EndpointService, ep *models.EndPoint) error {
			_, err := s.CreateWithStatus(ctx, ep, "x")
			return err
		},
		"update": func(s EndpointService, ep *models.EndPoint) error { _, err := s.Update(ctx, ep); return err },
		"update with EUI": func(s EndpointService, ep *models.EndPoint) error {
			_, err := s.UpdateWithEUI(ctx, 1, nil, ep)
			return err
		},
	}
	for name, save := range routes {
		t.Run(name, func(t *testing.T) {
			stub := &endpointStoreStub{persisted: &models.EndPoint{}}
			guarded := GuardEndpointKeyUse(NewEndpointService(stub, nil), mixed)

			require.ErrorIs(t, save(guarded, newRules), ErrRollingAndFixedKey)
			assert.NoError(t, save(guarded, oldRules), "an endpoint on the previous rules is not refused")
		})
	}
}

func TestKeyUseGuard_ThePreAttachedSaveRefusesToo(t *testing.T) {
	mixed := fixedKeyUse{use: blueprint.KeyUse{Known: true, Rolling: true, Fixed: true}}
	inner := &attachedStub{}
	guarded := GuardAttachedEndpointKeyUse(inner, mixed)

	_, err := guarded.CreateAttached(testutil.TestContext(), &models.EndPoint{RulesStatus: models.RulesActive})

	require.ErrorIs(t, err, ErrRollingAndFixedKey)
	assert.Zero(t, inner.stored, "nothing is stored")
}
