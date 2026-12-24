package stationview

import (
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// Sight is what one viewer may know of the stations a Directory resolved;
// a station outside them reads as another tenant's.
type Sight struct {
	everything bool
	own        map[uint64]models.OwnedStation
}

// Own is the viewer's own record of the station; false for a station the
// viewer may not know, and for an administrator's sight, which holds none.
func (s Sight) Own(eui uint64) (models.OwnedStation, bool) {
	station, own := s.own[eui]
	return station, own
}

// Shows reports whether the viewer may know the station.
func (s Sight) Shows(eui uint64) bool {
	if eui == NoStation {
		return false
	}
	if s.everything {
		return true
	}
	_, own := s.own[eui]
	return own
}

// Station is eui when the viewer may know it, else standIn; no station
// stays none.
func (s Sight) Station(eui, standIn uint64) uint64 {
	if eui == NoStation || s.Shows(eui) {
		return eui
	}
	return standIn
}

// Count counts the distinct stations the viewer may know.
func (s Sight) Count(euis []uint64) int64 {
	var count int64
	for _, eui := range distinctStations(euis) {
		if s.Shows(eui) {
			count++
		}
	}
	return count
}

// Uplinks is Uplink for each message.
func (s Sight) Uplinks(msgs []*mioty.ULDataMessage, standIn uint64) []*mioty.ULDataMessage {
	seen := make([]*mioty.ULDataMessage, len(msgs))
	for i, msg := range msgs {
		seen[i] = s.Uplink(msg, standIn)
	}
	return seen
}

// Uplink is the uplink as the viewer sees it, the stored one untouched. Only
// the viewer's own receptions are kept: another tenant's station is never
// named and its signal never shown. When a foreign station is the primary
// receiver, the strongest own reception takes its place, with its profile and mode; a reading no station
// of the viewer heard keeps no station, signal or station time and is marked
// ReceptionHidden, its station reading as standIn. What the stored uplink
// derives from how many stations heard it, its duplicate flag, is counted
// again over what the viewer sees (every foreign reception counting as one),
// and the operation id of a station the viewer may not know is dropped.
func (s Sight) Uplink(msg *mioty.ULDataMessage, standIn uint64) *mioty.ULDataMessage {
	if msg == nil || s.everything {
		return msg
	}
	seen := *msg
	own, foreign := s.split(msg.BaseStations)
	seen.BaseStations = own
	duplicate := len(own)+min(foreign, 1) > 1
	seen.Duplicate = &duplicate
	if s.Shows(msg.BsEui) {
		return &seen
	}
	seen.OpId = 0
	if best, ok := s.strongestOwn(msg.BaseStations); ok {
		seen.BsEui, seen.RxTime, seen.RxDuration = best.BsEui, best.RxTime, best.RxDuration
		seen.SNR, seen.RSSI, seen.EqSnr, seen.Subpackets = best.Snr, best.Rssi, best.EqSnr, best.Subpackets
		seen.Profile, seen.Mode = best.Profile, best.Mode
		return &seen
	}
	seen.BsEui, seen.RxTime, seen.RxDuration = standIn, 0, nil
	seen.SNR, seen.RSSI, seen.EqSnr, seen.Subpackets = 0, 0, nil, nil
	seen.Profile, seen.Mode = nil, nil
	seen.ReceptionHidden = true
	return &seen
}

// split is the viewer's own receptions, never nil for a listed reception, and
// how many receptions by other tenants' stations were left out.
func (s Sight) split(receptions []mioty.BaseStationReception) ([]mioty.BaseStationReception, int) {
	if receptions == nil {
		return nil, 0
	}
	own := make([]mioty.BaseStationReception, 0, len(receptions))
	for _, reception := range receptions {
		if s.Shows(reception.BsEui) {
			own = append(own, reception)
		}
	}
	return own, len(receptions) - len(own)
}

// strongestOwn is the viewer's reception with the best SNR, the first on a tie.
func (s Sight) strongestOwn(receptions []mioty.BaseStationReception) (mioty.BaseStationReception, bool) {
	var best mioty.BaseStationReception
	found := false
	for _, reception := range receptions {
		if !s.Shows(reception.BsEui) {
			continue
		}
		if !found || reception.Snr > best.Snr {
			best, found = reception, true
		}
	}
	return best, found
}
