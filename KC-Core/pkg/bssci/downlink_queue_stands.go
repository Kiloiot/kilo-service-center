package bssci

import (
	"context"
	"strconv"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

// ResumedDownlinkStore tells whether the command a stored dlDataQue carries may be written again.
type ResumedDownlinkStore interface {
	// StandsOnResume is false once the attempt is no longer handed over, its window can no longer be reached,
	// or the endpoint, its session, its key or the source of the command changed since it was prepared. A
	// command without an attempt stands only while its endpoint follows the previous rules.
	StandsOnResume(ctx context.Context, stored models.ResumedDownlink, now time.Time) (bool, error)
}

// The keys dlDataQueueMetadata writes.
const (
	queueMetadataTenant = "tenantID"
	queueMetadataQueID  = "queId"
)

// queuedDownlinkOf reads the owner, the endpoint and the queue id a stored dlDataQue carries.
func queuedDownlinkOf(op *PendingOperation) (tenantID int64, epEUI, queID uint64, ok bool) {
	tenantText, _ := op.Metadata[queueMetadataTenant].(string)
	tenant, err := strconv.ParseInt(tenantText, 10, 64)
	eui, hasEUI := parseMetadataEUI(op.Metadata[models.EventDetailKeyEpEui])
	que, hasQue := getNumericField(op.Metadata, queueMetadataQueID)
	return tenant, eui, uint64(que), err == nil && hasEUI && hasQue && que >= 0 //nolint:gosec // checked non-negative
}

// queuedDownlinkStands asks the store before a stored dlDataQue is written again; a record that cannot be read
// is sent as it is.
func (s *Server) queuedDownlinkStands(ctx context.Context, session *Session, op *PendingOperation) (bool, error) {
	tenantID, _, queID, ok := queuedDownlinkOf(op)
	if !ok {
		return true, nil
	}
	return s.resumedDownlinks.StandsOnResume(pkgcontext.WithTenantID(ctx, tenantID), models.ResumedDownlink{
		TenantID: tenantID, QueID: int64(queID), OperationID: op.OperationID, //nolint:gosec // read from an int64
		BsEUI: mioty.EUI64Bytes(session.BaseStationEUI), StationSessionID: session.DbSessionID,
	}, s.clock.Now())
}

// takeBackQueuedDownlink asks the station for a stored dlDataQue that no longer stands: it may hold it, so it is
// asked to give it up and the command waits again, not reported revoked, as when a station other than the
// serving one holds it.
func (s *Server) takeBackQueuedDownlink(ctx context.Context, session *Session, op *PendingOperation) {
	tenantID, epEUI, queID, ok := queuedDownlinkOf(op)
	if !ok {
		return
	}
	s.relocateHeldDownlink(ctx, session, tenantID, epEUI, storage.HeldDownlink{QueID: queID, BsEUI: session.BaseStationEUI})
}

// everythingStands is the store of a server built without one: every stored dlDataQue is written again.
type everythingStands struct{}

func (everythingStands) StandsOnResume(context.Context, models.ResumedDownlink, time.Time) (bool, error) {
	return true, nil
}

func resumedDownlinksOf(store ResumedDownlinkStore) ResumedDownlinkStore {
	if store == nil {
		return everythingStands{}
	}
	return store
}
