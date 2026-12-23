package stationview

import "github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"

// Sight is what one viewer may know of the stations a Directory resolved;
// a station outside them reads as another tenant's.
type Sight struct {
	everything    bool
	own           map[uint64]struct{}
	foreignSignal bool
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
// radio values under standIn.
func (s Sight) Uplink(msg *mioty.ULDataMessage, standIn uint64) *mioty.ULDataMessage {
	if msg == nil || s.everything {
		return msg
	}
	seen := *msg
	seen.BaseStations = s.receptions(msg.BaseStations, standIn)
	if s.Shows(msg.BsEui) {
		return &seen
	}
	if own, ok := s.strongestOwn(msg.BaseStations); ok {
		seen.BsEui, seen.RxTime, seen.RxDuration = own.BsEui, own.RxTime, own.RxDuration
		seen.SNR, seen.RSSI, seen.EqSnr, seen.Subpackets = own.Snr, own.Rssi, own.EqSnr, own.Subpackets
		return &seen
	}
	seen.BsEui = standIn
	if !s.foreignSignal {
		seen.SNR, seen.RSSI, seen.EqSnr, seen.Subpackets = 0, 0, nil, nil
	}
	return &seen
}

func (s Sight) receptions(receptions []mioty.BaseStationReception, standIn uint64) []mioty.BaseStationReception {
	if receptions == nil {
		return nil
	}
	seen := make([]mioty.BaseStationReception, len(receptions))
	for i, reception := range receptions {
		seen[i] = reception
		if s.Shows(reception.BsEui) {
			continue
		}
		seen[i].BsEui = standIn
		if !s.foreignSignal {
			seen[i].Snr, seen[i].Rssi, seen[i].EqSnr, seen[i].Subpackets = 0, 0, nil, nil
			seen[i].DlRxSnr, seen[i].DlRxRssi = nil, nil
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
