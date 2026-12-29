package interfaces

import (
	"context"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// PendingJoinTxRepository keeps the joins reserved for base station sessions;
// it is used inside a transaction that holds the endpoint row lock.
type PendingJoinTxRepository interface {
	// Reserve makes the join the endpoint's reservation: the holder is returned its own, a higher
	// attach counter replaces another station's, anything else is refused with storage.ErrJoinInProgress.
	Reserve(ctx context.Context, in models.JoinReservation) (*models.PendingJoin, error)
	// Reserved returns the endpoint's reservation, or storage.ErrNotFound.
	Reserved(ctx context.Context, tenantID, endpointID int64) (*models.PendingJoin, error)
	// HeldBy returns the reservation when this station session and operation hold it, else storage.ErrJoinNotCurrent.
	HeldBy(ctx context.Context, tenantID, endpointID, baseStationSessionID, operationID int64) (*models.PendingJoin, error)
	// Complete ends the reservation as completed and drops its key.
	Complete(ctx context.Context, join *models.PendingJoin) error
}

// ApplicationSessionKeyRepository keeps the forward secret application session key each endpoint has reached.
type ApplicationSessionKeyRepository interface {
	Get(ctx context.Context, tenantID, endpointID int64) (*models.ApplicationSessionKey, error)
	Save(ctx context.Context, key *models.ApplicationSessionKey) error
	// Delete drops the chain of an endpoint that can no longer continue it.
	Delete(ctx context.Context, tenantID, endpointID int64) error
}
