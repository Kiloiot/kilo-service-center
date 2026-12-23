package grpc

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
)

const (
	publicAPIPackage = "kilocenter.api.v1"
	moduleRoot       = "../.."
)

var stationFieldName = regexp.MustCompile(`(?i)(bs_?eui|base_?stations?|serving_bs)`)

// stationFieldProof says why an answer field that names or counts base
// stations cannot reveal another tenant's: either the named test shows it is
// hidden through stationview, or the reason says why the field only ever
// carries the caller's own stations.
type stationFieldProof struct {
	test   string
	reason string
}

const ownStationEndpoint = "admin or own-station endpoint, scoped by tenant: "

var stationFieldProofs = map[protoreflect.FullName]stationFieldProof{
	"kilocenter.api.v1.Message.bsEui":                          {test: "TestUplinks_NeverNameAnotherTenantsStation"},
	"kilocenter.api.v1.Message.base_stations":                  {test: "TestUplinks_NeverNameAnotherTenantsStation"},
	"kilocenter.api.v1.BaseStationReceptionInfo.bs_eui":        {test: "TestUplinks_NeverNameAnotherTenantsStation"},
	"kilocenter.api.v1.BaseStationMessage.bs_eui":              {test: "TestUplinks_StreamsNeverNameAnotherTenantsStation"},
	"kilocenter.api.v1.BaseStationMessage.base_stations":       {test: "TestUplinks_StreamsNeverNameAnotherTenantsStation"},
	"kilocenter.api.v1.BaseStationMessageStats.bs_eui":         {test: "TestUplinks_AnotherTenantsStationAnswersLikeAnUnknownOne"},
	"kilocenter.api.v1.DownlinkMessage.bs_eui":                 {test: "TestDownlinks_NeverNameAnotherTenantsStation"},
	"kilocenter.api.v1.DLRXStatus.bs_eui":                      {test: "TestDLRXStatus_NeverNamesAnotherTenantsStation"},
	"kilocenter.api.v1.DLRXStatusQuery.bs_eui":                 {test: "TestDLRXStatus_NeverNamesAnotherTenantsStation"},
	"kilocenter.api.v1.EndPoint.serving_bs_eui":                {test: "TestEndpoint_NeverNamesOrCountsAnotherTenantsStation"},
	"kilocenter.api.v1.AnalyticsOverview.active_base_stations": {test: "TestAnalytics_LeaveOutAnotherTenantsStations"},
	"kilocenter.api.v1.ActivityAnalytics.unique_base_stations": {test: "TestAnalytics_LeaveOutAnotherTenantsStations"},
	"kilocenter.api.v1.SignalQualityAnalytics.by_base_station": {test: "TestAnalytics_LeaveOutAnotherTenantsStations"},
	"kilocenter.api.v1.Statistics.basestation_message_counts":  {test: "TestGetStatistics_CountsOnlyTheTenantsOwnStations"},
	"kilocenter.api.v1.Statistics.total_basestations": {
		reason: ownStationEndpoint + "counts the tenant's registered stations (BaseStationRepository.GetStatistics filters by tenant_id)",
	},
	"kilocenter.api.v1.SystemStatus.active_basestations": {
		reason: ownStationEndpoint + "counts the tenant's online registered stations (BaseStationRepository.GetStatistics filters by tenant_id)",
	},
	"kilocenter.api.v1.BaseStation.bsEui": {
		reason: ownStationEndpoint + "BaseStationHandlers get, list, create and update read the tenant's own registered stations",
	},
	"kilocenter.api.v1.ListBaseStationsResponse.basestations": {
		reason: ownStationEndpoint + "BaseStationHandlers.ListBaseStations lists with the authenticated tenant id",
	},
	"kilocenter.api.v1.GetBaseStationStatsResponse.bsEui": {
		reason: ownStationEndpoint + "GetBaseStationStats resolves the station for the tenant first (TestRetained_GetBaseStationStats)",
	},
	"kilocenter.api.v1.GetBaseStationAvailabilityResponse.bsEui": {
		reason: ownStationEndpoint + "resolveBaseStationForMetrics refuses a station of another tenant (TestRetained_BaseStationMetrics_OwnerAndForeign)",
	},
	"kilocenter.api.v1.GetBaseStationMessagesReceivedResponse.bsEui": {
		reason: ownStationEndpoint + "resolveBaseStationForMetrics refuses a station of another tenant (TestRetained_BaseStationMetrics_OwnerAndForeign)",
	},
	"kilocenter.api.v1.GenerateCertificateResponse.bs_eui": {
		reason: ownStationEndpoint + "certificates.Service.GenerateCertificate refuses a station of another tenant (TestGenerateCertificate_CrossTenantDenied)",
	},
	"kilocenter.api.v1.BaseStationLocation.bs_eui": {
		reason: ownStationEndpoint + "ListAllBaseStationLocations is authz.AdminOnly, and an administrator sees every station",
	},
	"kilocenter.api.v1.CEInstanceInfo.active_basestation_count": {
		reason: ownStationEndpoint + "ListCEInstances is authz.AdminOnly",
	},
}

func publicAnswerStationFields(t *testing.T) []protoreflect.FullName {
	t.Helper()
	var found []protoreflect.FullName
	seen := map[protoreflect.FullName]bool{}
	var walk func(message protoreflect.MessageDescriptor)
	walk = func(message protoreflect.MessageDescriptor) {
		if seen[message.FullName()] {
			return
		}
		seen[message.FullName()] = true
		for i := 0; i < message.Fields().Len(); i++ {
			field := message.Fields().Get(i)
			if stationFieldName.MatchString(string(field.Name())) && field.Kind() != protoreflect.BoolKind {
				found = append(found, field.FullName())
			}
			if field.Message() != nil {
				walk(field.Message())
			}
		}
	}
	protoregistry.GlobalFiles.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		if string(file.Package()) != publicAPIPackage {
			return true
		}
		for i := 0; i < file.Services().Len(); i++ {
			methods := file.Services().Get(i).Methods()
			for j := 0; j < methods.Len(); j++ {
				walk(methods.Get(j).Output())
			}
		}
		return true
	})
	require.NotEmpty(t, found, "the scan reached no public answer")
	return found
}

func testExists(t *testing.T, name string) bool {
	t.Helper()
	exists := false
	err := fs.WalkDir(os.DirFS(moduleRoot), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || exists || entry.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return err
		}
		source, err := fs.ReadFile(os.DirFS(moduleRoot), path)
		exists = strings.Contains(string(source), "func "+name+"(t *testing.T)")
		return err
	})
	require.NoError(t, err)
	return exists
}

// A field of a public answer that names or counts base stations must be
// hidden through stationview, or only ever carry the caller's own stations;
// a new field fails here until it is listed with its proof.
func TestPublicAnswers_EveryStationFieldIsProvenHidden(t *testing.T) {
	found := publicAnswerStationFields(t)
	for _, name := range found {
		proof, listed := stationFieldProofs[name]
		assert.True(t, listed, "%s names or counts base stations: hide it through stationview (pkg/stationview) and list it in stationFieldProofs with the test that proves it", name)
		if listed {
			assert.NotEqual(t, proof.test == "", proof.reason == "", "%s needs exactly one of a test or a reason", name)
		}
	}
}

func TestPublicAnswers_StationFieldProofsAreCurrent(t *testing.T) {
	found := map[protoreflect.FullName]bool{}
	for _, name := range publicAnswerStationFields(t) {
		found[name] = true
	}
	for name, proof := range stationFieldProofs {
		assert.True(t, found[name], "%s is listed but no public answer carries it any more: remove the entry", name)
		if proof.test != "" {
			assert.True(t, testExists(t, proof.test), "%s names the test %s, which does not exist", name, proof.test)
		}
	}
}
