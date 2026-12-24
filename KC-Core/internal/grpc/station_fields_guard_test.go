package grpc

import (
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
)

// The federation package (kilocenter.federation.v1) is left out of the scan:
// it is the CE-to-ECE relay stream, which KC-Core only dials
// (internal/adapters/federation) and never serves to a tenant, and its bs_eui
// is internal to that link; TestFederationService_IsNeverServedToATenant keeps it so.
const (
	publicAPIPackage = "kilocenter.api.v1"
	moduleRoot       = "../.."
)

// stationFieldName finds answer fields by name, booleans and counts included;
// receptionDerivedFields names the fields that carry no such name yet derive
// from how many or which stations received something.
var stationFieldName = regexp.MustCompile(`(?i)(bs_?eui|base_?stations?|serving_bs|station|gateway|heard|(^|_)bs(_|$)|_bs$)`)

// stationFieldProof says why an answer field that names or counts base
// stations cannot reveal another tenant's: either the named test shows it is
// hidden through stationview, or the reason says why the field only ever
// carries the caller's own stations.
type stationFieldProof struct {
	tests  []string
	reason string
}

func proven(tests ...string) stationFieldProof { return stationFieldProof{tests: tests} }

var receptionDerivedFields = []protoreflect.FullName{
	"kilocenter.api.v1.Message.duplicate",
	"kilocenter.api.v1.BaseStationMessage.duplicate",
	"kilocenter.api.v1.Message.op_id",
	"kilocenter.api.v1.BaseStationMessage.op_id",
	"kilocenter.api.v1.Message.reception_hidden",
	"kilocenter.api.v1.EndPoint.last_signal_at",
	"kilocenter.api.v1.Event.source_name",
	"kilocenter.api.v1.Event.title",
	"kilocenter.api.v1.Event.description",
	"kilocenter.api.v1.Event.data",
	"kilocenter.api.v1.Alert.source_name",
	"kilocenter.api.v1.Alert.title",
	"kilocenter.api.v1.Alert.description",
	"kilocenter.api.v1.ErrorGroup.source_name",
	"kilocenter.api.v1.ErrorGroup.message",
}

// eventWrites prove that an event is written under a tenant without naming a
// station of another tenant: the writers file their events masked, and the
// events service reads only what is filed under the tenant.
var eventWrites = proven(
	"TestEvents_AnotherTenantsStationFindsNothing",
	"TestRecordQueueAck_ForeignStationIsNotNamed",
	"TestPropagationEvents_NeverCountTheNetworksStations",
	"TestEndpointAttachmentFailureEventNamesNoSessionOrStation",
	"TestADropEvictingAnotherTenantsPairFilesItsFinalReportUnderThatTenant",
)

const ownStationEndpoint = "admin or own-station endpoint, scoped by tenant: "

var stationFieldProofs = map[protoreflect.FullName]stationFieldProof{
	"kilocenter.api.v1.Message.bsEui":                          proven("TestUplinks_NeverNameAnotherTenantsStation"),
	"kilocenter.api.v1.Message.base_stations":                  proven("TestUplinks_NeverNameAnotherTenantsStation"),
	"kilocenter.api.v1.BaseStationReceptionInfo.bs_eui":        proven("TestUplinks_NeverNameAnotherTenantsStation"),
	"kilocenter.api.v1.BaseStationMessage.bs_eui":              proven("TestUplinks_StreamsNeverNameAnotherTenantsStation"),
	"kilocenter.api.v1.BaseStationMessage.base_stations":       proven("TestUplinks_StreamsNeverNameAnotherTenantsStation"),
	"kilocenter.api.v1.BaseStationMessageStats.bs_eui":         proven("TestUplinks_AnotherTenantsStationAnswersLikeAnUnknownOne"),
	"kilocenter.api.v1.DownlinkMessage.bs_eui":                 proven("TestDownlinks_NeverNameAnotherTenantsStation"),
	"kilocenter.api.v1.DLRXStatus.bs_eui":                      proven("TestDLRXStatus_NeverNamesAnotherTenantsStation"),
	"kilocenter.api.v1.DLRXStatusQuery.bs_eui":                 proven("TestDLRXStatus_NeverNamesAnotherTenantsStation"),
	"kilocenter.api.v1.EndPoint.serving_bs_eui":                proven("TestEndpoint_NeverNamesOrCountsAnotherTenantsStation"),
	"kilocenter.api.v1.AnalyticsOverview.active_base_stations": proven("TestAnalytics_LeaveOutAnotherTenantsStations"),
	"kilocenter.api.v1.ActivityAnalytics.unique_base_stations": proven("TestAnalytics_LeaveOutAnotherTenantsStations"),
	"kilocenter.api.v1.SignalQualityAnalytics.by_base_station": proven("TestAnalytics_LeaveOutAnotherTenantsStations"),
	"kilocenter.api.v1.Statistics.basestation_message_counts":  proven("TestGetStatistics_CountsOnlyTheTenantsOwnStations"),
	"kilocenter.api.v1.Message.duplicate":                      proven("TestUplinks_DuplicateFlagCountsOnlyWhatTheTenantSees", "TestUplink_TwoForeignReceptionsAreNotADuplicateToTheViewer"),
	"kilocenter.api.v1.BaseStationMessage.duplicate":           proven("TestUplinks_DuplicateFlagCountsOnlyWhatTheTenantSees", "TestUplink_TwoForeignReceptionsAreNotADuplicateToTheViewer"),
	"kilocenter.api.v1.Message.op_id":                          proven("TestUplinks_DuplicateFlagCountsOnlyWhatTheTenantSees", "TestUplink_TheOperationIdOfAForeignPrimaryIsNotShown"),
	"kilocenter.api.v1.BaseStationMessage.op_id":               proven("TestUplinks_DuplicateFlagCountsOnlyWhatTheTenantSees", "TestUplink_TheOperationIdOfAForeignPrimaryIsNotShown"),
	"kilocenter.api.v1.Message.reception_hidden":               proven("TestUplink_AReadingOnlyForeignStationsHeardHasNoStationSignalOrStationTime", "TestUplinks_AReadingNoOwnStationHeardIsMarkedHidden"),
	"kilocenter.api.v1.EndPoint.last_signal_at":                proven("TestGetEndPoint_ReportsTheOwnSignalWithItsDateAndTheServingStation", "TestLastReadings_ReadingNoOwnStationHeardShowsNothing"),
	"kilocenter.api.v1.Event.source_name":                      eventWrites,
	"kilocenter.api.v1.Event.title":                            eventWrites,
	"kilocenter.api.v1.Event.description":                      eventWrites,
	"kilocenter.api.v1.Event.data":                             eventWrites,
	"kilocenter.api.v1.Alert.source_name":                      eventWrites,
	"kilocenter.api.v1.Alert.title":                            eventWrites,
	"kilocenter.api.v1.Alert.description":                      eventWrites,
	"kilocenter.api.v1.ErrorGroup.source_name":                 eventWrites,
	"kilocenter.api.v1.ErrorGroup.message":                     eventWrites,
	"kilocenter.api.v1.ActivationFinding.base_stations": {
		reason: "only the system administrator may call the activation requests (TestAuthorizationMatrix)",
	},
	"kilocenter.api.v1.BaseStation.bs_config": {
		reason: ownStationEndpoint + "the configuration of a station the tenant registered",
	},
	"kilocenter.api.v1.OrganizationUser.is_base_station_admin": {
		reason: "a role flag of the user in the tenant, not a station",
	},
	"kilocenter.api.v1.UserMembership.is_base_station_admin": {
		reason: "a role flag of the user in the tenant, not a station",
	},
	"kilocenter.api.v1.User.is_base_station_manager": {
		reason: "a role flag of the user in the tenant, not a station",
	},
	"kilocenter.api.v1.UserRoles.base_station_manager": {
		reason: "a role flag of the user in the tenant, not a station",
	},
	"kilocenter.api.v1.Statistics.total_basestations": {
		reason: ownStationEndpoint + "counts the tenant's registered stations (BaseStationRepository.GetStatistics filters by tenant_id)",
	},
	"kilocenter.api.v1.SystemStatus.active_basestations": {
		reason: ownStationEndpoint + "counts the tenant's online registered stations (BaseStationRepository.GetStatistics filters by tenant_id)",
	},
	"kilocenter.api.v1.BaseStation.bsEui": {
		reason: ownStationEndpoint + "BaseStationHandlers get, list, create and update read the tenant's own registered stations",
	},
	"kilocenter.api.v1.ListBaseStationsResponse.station_limit": {
		reason: ownStationEndpoint + "the configured limit of stations a company may register, shown beside the company's own count",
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

func isReceptionDerived(name protoreflect.FullName) bool {
	return slices.Contains(receptionDerivedFields, name)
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
			if stationFieldName.MatchString(string(field.Name())) || isReceptionDerived(field.FullName()) {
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
			assert.NotEqual(t, len(proof.tests) == 0, proof.reason == "", "%s needs exactly one of tests or a reason", name)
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
		for _, test := range proof.tests {
			assert.True(t, testExists(t, test), "%s names the test %s, which does not exist", name, test)
		}
	}
}

func TestFederationService_IsNeverServedToATenant(t *testing.T) {
	var servers []string
	err := fs.WalkDir(os.DirFS(moduleRoot), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasPrefix(path, "api/gen/") {
			return err
		}
		source, err := fs.ReadFile(os.DirFS(moduleRoot), path)
		if strings.Contains(string(source), "RegisterFederationServiceServer") {
			servers = append(servers, path)
		}
		return err
	})
	require.NoError(t, err)
	assert.Empty(t, servers, "a server for the federation stream makes its station fields reach a caller: scan the package in the guard instead")
}
