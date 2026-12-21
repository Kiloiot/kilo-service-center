package propagation

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

const (
	stationTenant int64 = 7
	otherTenant   int64 = 9
)

func TestReach_ApprovedStationIncludesEveryTenant(t *testing.T) {
	reach := NewReach(true, stationTenant)
	assert.True(t, reach.Includes(stationTenant))
	assert.True(t, reach.Includes(otherTenant))
	_, ownOnly := reach.OwnTenant()
	assert.False(t, ownOnly)
}

func TestReach_UnapprovedStationIncludesOnlyItsOwnTenant(t *testing.T) {
	reach := NewReach(false, stationTenant)
	assert.True(t, reach.Includes(stationTenant), "a station is always sent its own tenant's endpoints")
	assert.False(t, reach.Includes(otherTenant))
	assert.False(t, reach.Includes(0), "nor an endpoint no tenant owns")
	tenant, ownOnly := reach.OwnTenant()
	assert.True(t, ownOnly)
	assert.Equal(t, stationTenant, tenant)
}

func TestReach_UnapprovedStationWithoutTenantIncludesNothing(t *testing.T) {
	var reach Reach
	assert.False(t, reach.Includes(0))
	assert.False(t, reach.Includes(stationTenant))
}

func TestReach_DetachmentReachesAsFarAsTheAttachmentAndOwnerlessOnesReachEveryStation(t *testing.T) {
	unapproved := NewReach(false, stationTenant)
	assert.True(t, unapproved.IncludesDetachment(stationTenant))
	assert.False(t, unapproved.IncludesDetachment(otherTenant), "another tenant's endpoint is never named to it")
	assert.True(t, unapproved.IncludesDetachment(0), "a deleted endpoint's key is revoked wherever it is held")
	assert.True(t, NewReach(true, stationTenant).IncludesDetachment(otherTenant))
}
