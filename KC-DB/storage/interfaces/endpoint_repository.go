package interfaces

import (
	"context"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// EndpointReader reads endpoint records by identity and by tenant, and lists
// the attachments every base station is sent.
type EndpointReader interface {
	Get(ctx context.Context, eui models.EUI) (*models.EndPoint, error)
	GetByEUI(ctx context.Context, tenantID int64, eui []byte) (*models.EndPoint, error)
	CountByTenant(ctx context.Context, tenantID int64) (int64, error)
	ListByTenantPaginated(ctx context.Context, tenantID int64, limit, offset int) ([]*models.EndPoint, error)
	GetByID(ctx context.Context, id int64, tenantID int64) (*models.EndPoint, error)
	// ListStationCandidates returns a page of the endpoints of every tenant a base station session may
	// lack work for, in ascending id after afterID, carrying the fields a propagate sends; stateUnknown
	// adds the detached endpoints.
	ListStationCandidates(ctx context.Context, sessionID int64, stateUnknown bool, afterID int64, limit int) (models.EndpointPage, error)
	// StationAttachmentsOf returns what the base station session confirmed for the endpoints.
	StationAttachmentsOf(ctx context.Context, sessionID int64, endpointIDs []int64) ([]models.StationAttachment, error)
	// StationStateKnown reports whether the service center knows what the base station session holds.
	StationStateKnown(ctx context.Context, sessionID int64) (bool, error)
	// StationRemovedEndpoints lists the endpoints removed while the session's station still held them.
	StationRemovedEndpoints(ctx context.Context, sessionID int64) ([]models.RemovedStationEndpoint, error)
}

// EndpointWriter creates, updates and deletes endpoint records.
type EndpointWriter interface {
	Create(ctx context.Context, endpoint *models.EndPoint) error
	// CreateWithStatus creates the endpoint and records its attachment status in one transaction.
	CreateWithStatus(ctx context.Context, endpoint *models.EndPoint, status string) error
	Update(ctx context.Context, endpoint *models.EndPoint) error
	UpdateWithEUI(ctx context.Context, tenantID int64, oldEui []byte, endpoint *models.EndPoint) (*models.EndPoint, error)
	CheckEUIUnique(ctx context.Context, eui []byte) error
	DeleteByTenant(ctx context.Context, tenantID int64, eui []byte) (int64, error)
}

// EndpointLifecycleRepository records the protocol-driven state an endpoint accumulates over its life:
// registration, attach/detach sessions, radio metrics and last-seen bookkeeping.
type EndpointLifecycleRepository interface {
	UpdateLastSeen(ctx context.Context, tenantID int64, eui models.EUI, frameCount uint32) error
	UpdateRadioMetricsSelective(ctx context.Context, tenantID int64, eui models.EUI, update models.RadioMetricsUpdate) error
	EndpointRegistrationUpdate(ctx context.Context, tenantID int64, endpointID int64, p models.EndpointRegistrationParams) error
	EndpointAttachmentStateUpdate(ctx context.Context, tenantID int64, endpointID int64, p models.EndpointAttachmentStateParams) error
	// AttachmentStands reports whether the endpoint is attached by exactly the decision made at decidedAt.
	AttachmentStands(ctx context.Context, tenantID, endpointID int64, decidedAt *time.Time) (bool, error)
	// DetachmentStands reports whether no endpoint with the EUI is attached by a decision made after
	// decidedAt, or by any decision when decidedAt is nil.
	DetachmentStands(ctx context.Context, epEUI uint64, decidedAt *time.Time) (bool, error)
	// RecordStationMayHold records that a base station session took an attach that no longer stands.
	RecordStationMayHold(ctx context.Context, held models.StationMayHold) error
	// MarkStationSynchronized records that a synchronization of a session of unknown state went through every endpoint.
	MarkStationSynchronized(ctx context.Context, sessionID int64) error
	// ForgetRemovedEndpoint drops the record of a removed endpoint once the station answered its detach.
	ForgetRemovedEndpoint(ctx context.Context, sessionID int64, eui models.EUI) error
	// ConfirmStationAttachment records a base station session's answer to the propagate of one decision
	// and reports whether it was new; an answer for a decision the endpoint moved on from records nothing.
	ConfirmStationAttachment(ctx context.Context, confirmation models.StationConfirmation) (bool, error)
	// MarkAttachmentPropagated records a completed attach propagate of the attachment decided at decidedAt
	// while it stands; a non-nil servingEUI names the endpoint's station until one hears it.
	MarkAttachmentPropagated(ctx context.Context, tenantID, endpointID int64, decidedAt *time.Time, servingEUI *uint64) error
	EndpointDetachStateUpdate(ctx context.Context, tenantID int64, endpointID int64, p models.EndpointDetachStateParams) error
	TransitionEndpointStatus(ctx context.Context, tenantID int64, endpointID int64, status string) (bool, error)
	// RestateEndpointStatus sets ep_status and records the time even when the status stays.
	RestateEndpointStatus(ctx context.Context, tenantID int64, endpointID int64, status string) (bool, error)
	GetPreferredBsEui(ctx context.Context, tenantID int64, epEui []byte) (*uint64, bool, error)
	// RestartPacketCounter zeroes the counters an over-the-air attach restarts (radio protocol §3.6.5.3).
	RestartPacketCounter(ctx context.Context, tenantID int64, endpointID int64) error
	// LockAttachCounter reads the attach counter and holds the endpoint row until the
	// transaction ends, so attaches of one endpoint run one at a time.
	LockAttachCounter(ctx context.Context, tenantID int64, endpointID int64) (*uint32, error)
	// AdvanceSession counts a completed over-the-air attachment under the row lock and returns the new
	// session number; an endpoint that was moving to the new rules goes back to the previous ones.
	AdvanceSession(ctx context.Context, tenantID int64, endpointID int64) (int64, error)
	// MarkApplicationKeyNeedsNew records that the endpoint's rolling application key cannot be continued.
	MarkApplicationKeyNeedsNew(ctx context.Context, tenantID int64, endpointID int64) error
	// EraseApplicationKey removes the original application key of an endpoint on the new rules;
	// its status stays and the key chain carries on.
	EraseApplicationKey(ctx context.Context, tenantID int64, endpointID int64) error
	// MarkFirstReading records that a reading proved the session with the given number and reports
	// whether this call was the first to do so.
	MarkFirstReading(ctx context.Context, tenantID int64, endpointID int64, sessionNumber int64, at time.Time) (bool, error)
}

// EndpointRepository is the full endpoint persistence surface; consumers depend on
// the narrower interfaces above and only the storage layer implements the union.
type EndpointRepository interface {
	EndpointReader
	EndpointWriter
	EndpointLifecycleRepository
}
