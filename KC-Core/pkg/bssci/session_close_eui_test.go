package bssci

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

const (
	closingOperatorTenant = int64(1)
	closedStationTenant   = int64(22)
	closingOperatorUser   = "00000000-0000-0000-0000-000000000001"
)

// tenantRecordingRegistry records the tenant each offline transition ran for.
type tenantRecordingRegistry struct {
	interopConnectionService
	offlineTenants []int64
	offlineUsers   []string
}

func (r *tenantRecordingRegistry) DisconnectBaseStationIfCurrent(ctx context.Context, _ [8]byte, _ string) error {
	tenant, _ := pkgcontext.GetTenantID(ctx)
	r.offlineTenants = append(r.offlineTenants, tenant)
	user, _ := pkgcontext.GetUserID(ctx)
	r.offlineUsers = append(r.offlineUsers, user)
	return nil
}

// Closing by EUI reports whether the station held a live session: only the
// connected station has one to close, and only once.
func TestCloseSessionByEUI_ReportsWhetherASessionWasClosed(t *testing.T) {
	server, session, _ := newPingServer(t, &stationEventLog{})

	assert.False(t, server.CloseSessionByEUI(testutil.TestContext(), uint64(TestBsEui02)), "a station without a session")
	assert.True(t, server.CloseSessionByEUI(testutil.TestContext(), session.BaseStationEUI), "the connected station")
	assert.Nil(t, server.GetSessionByEUI(session.BaseStationEUI), "its session is gone")
	assert.False(t, server.CloseSessionByEUI(testutil.TestContext(), session.BaseStationEUI), "nothing left to close")
}

// An administrator acting from their own organization closes another
// organization's station: the station goes offline in its own tenant.
func TestCloseSessionByEUI_TakesTheStationOfflineInItsOwnTenant(t *testing.T) {
	server, session, _ := newPingServer(t, &stationEventLog{})
	session.ResolvedTenantID = closedStationTenant
	registry := &tenantRecordingRegistry{}
	server.connectionRegistry = registry

	operatorCtx := pkgcontext.WithUserID(pkgcontext.WithTenantID(testutil.TestContext(), closingOperatorTenant), closingOperatorUser)
	assert.True(t, server.CloseSessionByEUI(operatorCtx, session.BaseStationEUI))
	assert.Equal(t, []int64{closedStationTenant}, registry.offlineTenants)
	assert.Equal(t, []string{closingOperatorUser}, registry.offlineUsers, "the offline transition names who closed the session")
}
