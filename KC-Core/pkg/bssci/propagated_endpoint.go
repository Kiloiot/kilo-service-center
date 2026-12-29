package bssci

import (
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// PropagatedEndpoint is the endpoint a propagate is sent for, the tenant that
// owns it and the attachment decision the propagate distributes. TenantID and
// ID are zero for an EUI no tenant owns; DecidedAt is nil when the decision
// is unknown or was recorded before decisions were timed; the setup and
// session numbers name the endpoint's keys and join the decision was made for.
type PropagatedEndpoint struct {
	EUI           uint64
	TenantID      int64
	ID            int64
	DecidedAt     *time.Time
	SetupNumber   int64
	SessionNumber int64
}

// PropagatedEndpointOf names a stored endpoint for the tenant that owns it,
// with the attachment decision it was read with.
func PropagatedEndpointOf(endpoint *models.EndPoint) PropagatedEndpoint {
	return PropagatedEndpoint{
		EUI: endpoint.EUI.ToUint64(), TenantID: endpoint.TenantID, ID: endpoint.ID,
		DecidedAt: endpoint.AttachmentChangedAt, SetupNumber: endpoint.SetupNumber, SessionNumber: endpoint.SessionNumber,
	}
}

func (e PropagatedEndpoint) hasOwner() bool { return e.TenantID > 0 && e.ID > 0 }

// StationFilter tells whether the stations of a tenant are sent an attPrp.
type StationFilter func(stationTenantID int64) bool

// AttachPropagate is the attPrp of an attachment decision (BSSCI §5.8.1); a
// base station is sent it only while exactly that decision stands.
type AttachPropagate struct {
	Endpoint PropagatedEndpoint
	// Stations names the base stations the attPrp may be sent to by the tenant each serves; nil is every station.
	Stations      StationFilter
	NwkSnKey      []byte
	ShAddr        uint16
	Bidi          bool
	LastPacketCnt uint32
	DualChan      bool
	Repetition    bool
	WideCarrOff   bool
	LongBlkDist   bool
}

// AttachPropagateOf builds the attPrp of a stored endpoint operating on
// nwkSnKey, carrying the attachment decision it was read with.
func AttachPropagateOf(endpoint *models.EndPoint, nwkSnKey []byte) AttachPropagate {
	var shAddr uint16
	if endpoint.ShAddr != nil {
		shAddr = *endpoint.ShAddr
	}
	return AttachPropagate{
		Endpoint:      PropagatedEndpointOf(endpoint),
		NwkSnKey:      nwkSnKey,
		ShAddr:        shAddr,
		Bidi:          endpoint.Bidi,
		LastPacketCnt: endpoint.LastPacketCnt,
		DualChan:      endpoint.DualChan,
		Repetition:    endpoint.Repetition,
		WideCarrOff:   endpoint.WideCarrOff,
		LongBlkDist:   endpoint.LongBlkDist,
	}
}
