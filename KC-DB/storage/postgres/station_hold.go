package postgres

import (
	"context"
	"fmt"
)

// sqlStationHoldsEndpoint is the condition on endpoint row e that the base station session $N confirmed exactly
// its present attachment, setup and session; one definition for sending and for resuming.
func sqlStationHoldsEndpoint(sessionParam string) string {
	return fmt.Sprintf(sqlStationHoldsEndpointFmt, sessionParam)
}

const sqlStationHoldsEndpointFmt = `EXISTS (SELECT 1 FROM station_attachments sa
	        WHERE sa.basestation_session_id = %s AND sa.ep_eui = e.ep_eui AND sa.decision = 'attached'
	          AND sa.decided_at IS NOT DISTINCT FROM e.attachment_changed_at
	          AND sa.setup_number = e.setup_number AND sa.session_number = e.session_number)`

var sqlStationConfirmed = `SELECT ` + sqlStationHoldsEndpoint("$2") + ` FROM endpoints e WHERE e.id = $1`

// StationHoldsEndpoint tells whether the station session confirmed holding exactly this endpoint, in its present setup and session.
func (p *DownlinkPreparation) StationHoldsEndpoint(ctx context.Context, stationSessionID, endpointID int64) (bool, error) {
	return p.stationConfirmedBy(ctx, p.tx.tx, stationSessionID, endpointID)
}

func (p *DownlinkPreparation) stationConfirmedBy(ctx context.Context, db interface {
	GetContext(ctx context.Context, dest interface{}, query string, args ...interface{}) error
}, stationSessionID, endpointID int64) (bool, error) {
	var held bool
	if err := db.GetContext(ctx, &held, sqlStationConfirmed, endpointID, stationSessionID); err != nil {
		return false, fmt.Errorf("%s: %w", errWrapStationHoldsEndpoint, err)
	}
	return held, nil
}
