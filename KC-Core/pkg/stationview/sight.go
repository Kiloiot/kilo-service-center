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

// Uplink is the uplink as the viewer sees it, the stored one untouched. A
// reception by another tenant's station names standIn instead; when such a
// station is the primary receiver, the strongest reception by a station the
// viewer may know takes its place, and without one the uplink keeps its
// radio values under standIn. What the stored uplink derives from how many
// stations heard it, its duplicate flag, is counted again over the receptions
// the viewer sees, and the operation id of a station the viewer may not know
// is dropped.
func (s Sight) Uplink(msg *mioty.ULDataMessage, standIn uint64) *mioty.ULDataMessage {
	if msg == nil || s.everything {
		return msg
	}
	seen := *msg
	seen.BaseStations = s.receptions(msg.BaseStations, standIn)
	duplicate := len(seen.BaseStations) > 1
	seen.Duplicate = &duplicate
	if s.Shows(msg.BsEui) {
		return &seen
	}
	seen.OpId = 0
	if own, ok := s.strongestOwn(msg.BaseStations); ok {
		seen.BsEui, seen.RxTime, seen.RxDuration = own.BsEui, own.RxTime, own.RxDuration
		seen.SNR, seen.RSSI, seen.EqSnr, seen.Subpackets = own.Snr, own.Rssi, own.EqSnr, own.Subpackets
		return &seen
	}
	seen.BsEui = standIn
	return &seen
}

// receptions keeps the viewer's own receptions and merges every reception by
// another tenant's station into one under standIn, the strongest by SNR (the
// first on a tie), at the place of the first, so the rows never count them.
func (s Sight) receptions(receptions []mioty.BaseStationReception, standIn uint64) []mioty.BaseStationReception {
	if receptions == nil {
		return nil
	}
	seen := make([]mioty.BaseStationReception, 0, len(receptions))
	foreignAt := -1
	for _, reception := range receptions {
		if s.Shows(reception.BsEui) {
			seen = append(seen, reception)
			continue
		}
		reception.BsEui = standIn
		switch {
		case foreignAt < 0:
			foreignAt = len(seen)
			seen = append(seen, reception)
		case reception.Snr > seen[foreignAt].Snr:
			seen[foreignAt] = reception
		}
	}
	return seen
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
