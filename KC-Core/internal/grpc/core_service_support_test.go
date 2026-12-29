package grpc

import (
	"context"
	"time"

	"github.com/Kiloiot/kilo-service-center/pkg/clock"

	bpresolver "github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/bssci/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/downlinks"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/grpcservices"
	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/basestation"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/scheduler"
)

// coreFields is the flat collaborator set tests wire; testCoreService fans it
// out into the handler groups the facade embeds.
type coreFields struct {
	activator              EndpointActivator
	commandSources         CommandSourceDecider
	endpointSvc            grpcservices.EndpointService
	basestationSvc         grpcservices.BaseStationService
	messageSvc             messageSvcFake
	downlinkCmd            bssci.DownlinkCommander
	revoker                downlinks.Revoker
	sessionDir             bssci.SessionDirectory
	ulScheduler            scheduler.ULTransmitScheduler
	statusReq              bssci.StatusRequester
	pingCmd                bssci.PingCommander
	log                    logger.Logger
	statsStore             MessageStore
	dlrxStorage            DLRXStatusQueryStorage
	systemStatusSvc        grpcservices.SystemStatusService
	scaciQueuer            downlinks.Queuer
	scEui                  uint64
	scVendor               string
	scModel                string
	scName                 string
	scSwVersion            string
	edition                string
	endpointAttachmentSvc  grpcservices.EndpointAttachmentService
	analyticsSvc           grpcservices.AnalyticsService
	eventSvc               EventFeed
	alertSvc               grpcservices.AlertService
	scaciMonitorSvc        grpcservices.ScaciMonitoringService
	certSvc                grpcservices.CertificateService
	blueprintSvc           grpcservices.BlueprintService
	msgListingSvc          grpcservices.MessageListingService
	integrationSvc         grpcservices.IntegrationService
	statisticsSvc          grpcservices.StatisticsService
	endpointStatsStore     EndpointStatsStore
	registrationWindow     grpcservices.RegistrationWindow
	opStatusAdapter        OperationStatusAdapter
	activitySvc            grpcservices.ActivityService
	serviceStart           time.Time
	endpointActivityWindow time.Duration
	bssciSessionCloser     BSSCISessionCloser
	bsEventRecorder        basestation.EventRecorder
	audit                  AuditRecorder
	platformTenantID       int64
	orgMapper              OrgMapper
	ceBootstrapSvc         CEBootstrapHandler
	ceRegistrySvc          CERegistryHandler
	availabilityReader     BaseStationAvailabilityReader
	messageBucketReader    BaseStationMessageBucketReader
	snapshotModes          SnapshotOnlyModeStore
	pinner                 BlueprintPinner
	stationView            StationSight
}

// switchOff is a tenant switch store that is off for every tenant.
type switchOff struct{}

func (switchOff) GetSnapshotOnlyDecoding(context.Context, int64) (bool, error) {
	return false, nil
}
func (switchOff) SetSnapshotOnlyDecoding(context.Context, int64, bool) error { return nil }

// nothingToPin is a pinner for a tenant whose endpoints all have a snapshot.
type nothingToPin struct{}

func (nothingToPin) Pin(context.Context, int64, bool) ([]bpresolver.PinResult, error) {
	return nil, nil
}

// everyStation is a station view under which the caller knows every station.
func everyStation() StationSight {
	return stationtest.Directory(stationtest.Everyone{})
}

// withRequiredTestDeps completes deps with a switch that is off for every
// tenant, a pinner with nothing to pin and a station view that hides nothing.
func withRequiredTestDeps(d CoreServiceDeps) CoreServiceDeps {
	d.Endpoints.StationView = everyStation()
	d.DLRX.StationView = everyStation()
	d.Endpoints.Modes = switchOff{}
	d.Blueprints.Modes = switchOff{}
	d.Blueprints.Clock = clock.SystemClock{}
	d.SnapshotOnly = SnapshotOnlyHandlerDeps{Modes: switchOff{}, Pinner: nothingToPin{}}
	d.Activation = &fakeActivator{}
	d.CommandSources = &fakeSourceDecider{}
	return d
}

func testCoreService(f coreFields) *CoreService {
	if f.snapshotModes == nil {
		f.snapshotModes = switchOff{}
	}
	if f.pinner == nil {
		f.pinner = nothingToPin{}
	}
	if f.stationView == nil {
		f.stationView = everyStation()
	}
	recorder := f.audit
	if recorder == nil {
		recorder = &captureAuditRecorder{}
	}
	return &CoreService{
		EndpointHandlers:      &EndpointHandlers{endpointSvc: f.endpointSvc, blueprintSvc: f.blueprintSvc, endpointAttachmentSvc: f.endpointAttachmentSvc, endpointStatsStore: f.endpointStatsStore, registrationWindow: f.registrationWindow, opStatusAdapter: f.opStatusAdapter, audit: recorder, endpointActivityWindow: f.endpointActivityWindow, clock: clock.SystemClock{}, stationView: f.stationView, modes: f.snapshotModes, log: f.log},
		BaseStationHandlers:   &BaseStationHandlers{basestationSvc: f.basestationSvc, statsStore: f.statsStore, statusReq: f.statusReq, pingCmd: f.pingCmd, sessionDir: f.sessionDir, bssciSessionCloser: f.bssciSessionCloser, bsEventRecorder: f.bsEventRecorder, audit: recorder, availabilityReader: f.availabilityReader, messageBucketReader: f.messageBucketReader, orgMapper: f.orgMapper, log: f.log},
		DownlinkHandlers:      testDownlinkHandlers(downlinkFakes{messages: f.messageSvc, queuer: f.scaciQueuer, revoker: f.revoker, endpoints: f.endpointSvc, audit: recorder, stations: f.stationView}),
		ULTransmitHandlers:    &ULTransmitHandlers{scheduler: f.ulScheduler, log: f.log},
		DLRXHandlers:          &DLRXHandlers{queries: f.dlrxStorage, statuses: f.messageSvc, stations: f.messageSvc, stationView: f.stationView, command: f.downlinkCmd, sessions: f.sessionDir, log: f.log},
		MessageHandlers:       &MessageHandlers{msgListingSvc: f.msgListingSvc, activitySvc: f.activitySvc, log: f.log},
		AnalyticsHandlers:     &AnalyticsHandlers{analyticsSvc: f.analyticsSvc, eventSvc: f.eventSvc, alertSvc: f.alertSvc, log: f.log},
		CertificateHandlers:   &CertificateHandlers{certSvc: f.certSvc, audit: recorder, platformTenantID: f.platformTenantID, log: f.log},
		BlueprintHandlers:     &BlueprintHandlers{blueprintSvc: f.blueprintSvc, endpointSvc: f.endpointSvc, modes: f.snapshotModes, snapClock: clock.SystemClock{}, audit: recorder, log: f.log},
		IntegrationHandlers:   &IntegrationHandlers{integrationSvc: f.integrationSvc, audit: recorder, log: f.log},
		ScaciHandlers:         &ScaciHandlers{scaciMonitorSvc: f.scaciMonitorSvc, log: f.log},
		FederationHandlers:    &FederationHandlers{ceBootstrapSvc: f.ceBootstrapSvc, ceRegistrySvc: f.ceRegistrySvc, log: f.log},
		SystemHandlers:        &SystemHandlers{statisticsSvc: f.statisticsSvc, systemStatusSvc: f.systemStatusSvc, scEui: f.scEui, scVendor: f.scVendor, scModel: f.scModel, scName: f.scName, scSwVersion: f.scSwVersion, edition: f.edition, serviceStart: f.serviceStart, log: f.log},
		ActivationHandlers:    &ActivationHandlers{activator: f.activator, audit: recorder, log: f.log},
		CommandSourceHandlers: &CommandSourceHandlers{decider: f.commandSources, audit: recorder, log: f.log},
		SnapshotOnlyHandlers:  &SnapshotOnlyHandlers{modes: f.snapshotModes, pinner: f.pinner, audit: recorder, log: f.log},
	}
}

// testServiceStart is the process start every handler test reports uptime from.
var testServiceStart = time.Date(2026, 9, 2, 8, 0, 0, 0, time.UTC)
