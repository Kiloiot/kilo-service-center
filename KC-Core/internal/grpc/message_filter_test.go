package grpc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

const regionalTestProfile = "DC927W"

// The regional profile is an opaque name: a listing filters by it and
// returns it exactly as it was received.
func TestMessageListing_KeepsTheRegionalProfile(t *testing.T) {
	filters, err := buildMessageFilters(messageFilterRequest{profile: regionalTestProfile})
	require.NoError(t, err)
	assert.Equal(t, regionalTestProfile, filters.Profile)

	profile := regionalTestProfile
	listed := ulDataMessageToProto(&mioty.ULDataMessage{BaseStations: []mioty.BaseStationReception{{Profile: &profile}}})
	require.Len(t, listed.BaseStations, 1)
	assert.Equal(t, regionalTestProfile, listed.BaseStations[0].GetProfile().GetValue())
}
