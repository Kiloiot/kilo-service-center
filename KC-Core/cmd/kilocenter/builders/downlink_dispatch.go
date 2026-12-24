package builders

import (
	bssciservices "github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/adapters"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/postgres"
)

// newRulesDownlinkDispatcher gives each endpoint the dispatcher of the rules it follows.
func newRulesDownlinkDispatcher(
	infra *Infrastructure, server *bssci.Server, definitions bssciservices.CommandDefinitions, previous bssci.DownlinkDispatcher,
) (bssci.DownlinkDispatcher, error) {
	window := infra.Config.Protocol.DownlinkWindow
	preparer, err := bssciservices.NewCommandPreparer(
		infra.Repos.Endpoints, definitions,
		commandPreparationTxBridge{run: adapters.NewDownlinkPreparationTransactionAdapter(infra.Storage).Run},
		bssciservices.WindowTiming{Transport: window.Transport, Lead: window.Lead, MaxSampleAge: window.MaxClockSampleAge},
		infra.Clock.Now,
	)
	if err != nil {
		return nil, err
	}
	active, err := bssciservices.NewActiveDispatcher(
		infra.LoggerIface, preparer, postgres.NewDownlinkAttemptRepository(infra.Storage.Sqlx()),
		infra.Repos.Downlinks, infra.Repos.Messages, server.SendDLDataQueueOp, infra.Clock,
	)
	if err != nil {
		return nil, err
	}
	holds := postgres.NewDownlinkHolds(infra.Storage.Sqlx())
	return bssciservices.NewRulesDispatcher(infra.LoggerIface,
		models.ByRules[bssci.DownlinkDispatcher]{Previous: previous, Active: active}, holds, holds)
}
