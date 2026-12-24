package bssciservices

import (
	"context"
	"encoding/binary"
	"errors"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/bssci"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// ownedUplinkPipeline ingests an uplink whose owner and endpoint are resolved.
type ownedUplinkPipeline interface {
	ingest(payload *bssci.UplinkPayload, opts bssci.UplinkIngestOptions, owner *UplinkOwner, endpoint *models.EndPoint) (*bssci.IngestResult, error)
}

type previousPipeline struct{ svc *UplinkIngestServiceImpl }

func (p previousPipeline) ingest(payload *bssci.UplinkPayload, opts bssci.UplinkIngestOptions, owner *UplinkOwner, _ *models.EndPoint) (*bssci.IngestResult, error) {
	return p.svc.IngestOwned(payload, opts, owner)
}

type activePipeline struct{ collector *ReadingCollector }

func (p activePipeline) ingest(payload *bssci.UplinkPayload, opts bssci.UplinkIngestOptions, owner *UplinkOwner, endpoint *models.EndPoint) (*bssci.IngestResult, error) {
	return p.collector.Collect(payload, opts, owner, endpoint)
}

// StationAnswerReader finds the answer a station was given for an operation, storage.ErrNotFound for none.
type StationAnswerReader interface {
	AnswerFor(ctx context.Context, stationSessionID, opID int64) (*models.StationAnswer, error)
}

// RoutedUplinkIngest sends each uplink down the pipeline of the rules its endpoint follows.
type RoutedUplinkIngest struct {
	owners    *UplinkOwnerResolver
	endpoints EndpointResolver
	answers   StationAnswerReader
	previous  *UplinkIngestServiceImpl
	pipelines models.ByRules[ownedUplinkPipeline]
}

// NewRoutedUplinkIngest creates the switch between the previous and the new pipeline.
func NewRoutedUplinkIngest(owners *UplinkOwnerResolver, endpoints EndpointResolver, answers StationAnswerReader, previous *UplinkIngestServiceImpl, collector *ReadingCollector) *RoutedUplinkIngest {
	return &RoutedUplinkIngest{
		owners: owners, endpoints: endpoints, answers: answers, previous: previous,
		pipelines: models.ByRules[ownedUplinkPipeline]{Previous: previousPipeline{previous}, Active: activePipeline{collector}},
	}
}

// Ingest implements bssci.UplinkIngestService. The pipeline follows the endpoint's rules, whether the uplink came from a
// station session or was relayed (a relayed one has no session of its own and no stored answer).
func (r *RoutedUplinkIngest) Ingest(ctx context.Context, payload *bssci.UplinkPayload, opts bssci.UplinkIngestOptions) (*bssci.IngestResult, error) {
	if opts.StationSessionID > 0 {
		if answer, err := r.answers.AnswerFor(ctx, opts.StationSessionID, payload.OpID); err == nil {
			return &bssci.IngestResult{IsDuplicate: true, IsPending: true, MessageID: answer.ReadingID.String()}, nil
		} else if !errors.Is(err, storage.ErrNotFound) {
			return nil, err
		}
	}
	owner, err := r.owners.Resolve(ctx, payload, opts)
	if err != nil {
		return nil, err
	}
	eui := make([]byte, 8)
	binary.BigEndian.PutUint64(eui, payload.EpEUI)
	endpoint, err := r.endpoints.GetByEUI(owner.Ctx, owner.TenantID, eui)
	if errors.Is(err, storage.ErrNotFound) {
		return r.previous.IngestOwned(payload, opts, owner)
	}
	if err != nil {
		return nil, err
	}
	return r.pipelines.For(endpoint.RulesStatus).ingest(r.heard(payload, opts), opts, owner, endpoint)
}

func (r *RoutedUplinkIngest) heard(payload *bssci.UplinkPayload, opts bssci.UplinkIngestOptions) *bssci.UplinkPayload {
	heard := *payload
	heard.BsEUI = r.previous.stationOf(payload, opts)
	return &heard
}
