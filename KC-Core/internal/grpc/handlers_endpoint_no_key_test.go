package grpc

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/authz"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

const removedRevealKeysField = 3

var (
	answerNetworkKey = bytes.Repeat([]byte{0xA1}, 16)
	answerAppKey     = bytes.Repeat([]byte{0xB2}, 16)
)

// A request from a client older than the update still carries the removed
// reveal_keys flag; no answer holds a key, for a company or an administrator.
func TestGetEndPoint_AnOldClientAskingForKeysGetsNoKeyFromAnyone(t *testing.T) {
	old := protowire.AppendTag(nil, 1, protowire.BytesType)
	old = protowire.AppendString(old, testActiveEpEui)
	old = protowire.AppendTag(old, removedRevealKeysField, protowire.VarintType)
	old = protowire.AppendVarint(old, 1)
	var req pb.GetEndPointRequest
	require.NoError(t, proto.Unmarshal(old, &req))
	endpoints := &mockEndpointSvcIsolation{
		getByEUIFunc: func(_ context.Context, _ []byte, tenantID int64) (*models.EndPoint, error) {
			return &models.EndPoint{TenantID: tenantID, EUI: models.EUIFromString(testActiveEpEui),
				NwkSnKey: answerNetworkKey, AppKey: answerAppKey}, nil
		},
	}
	svc := testCoreService(coreFields{endpointSvc: endpoints, log: logger.NewNop()})

	for name, ctx := range map[string]context.Context{
		"company":       contextForTenant(testOwnerTenant),
		"administrator": authz.WithRoles(contextForTenant(testOwnerTenant), authz.AllRoles),
	} {
		resp, err := svc.GetEndPoint(ctx, &req)

		require.NoError(t, err, name)
		wire, err := proto.Marshal(resp)
		require.NoError(t, err, name)
		assert.Empty(t, resp.NwkSnKey, name)
		assert.Empty(t, resp.AppKey, name)
		assert.False(t, bytes.Contains(wire, answerNetworkKey) || bytes.Contains(wire, answerAppKey), "%s: a key is in the answer", name)
		assert.True(t, resp.NwkSnKeySet && resp.AppKeySet, "%s: only the fact that a key is stored is shown", name)
	}
}
