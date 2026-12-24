package models

import (
	"bytes"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// ArrivalOrder applies the matching order to a copy that arrives:
//  1. the same station operation again is a retry and gets the stored answer; a relayed copy (no station session) heard
//     by the same station at the same radio time with the same content is the same reception and adds nothing;
//  2. the same station at another radio time is a repeat of the number, a transmission of its own;
//  3. otherwise the same registration, setup, session and number is the same transmission, whatever the content;
//  4. a decision that accepted no reading closes nothing: another content then opens a transmission of its own.
type ArrivalOrder struct{}

// Match returns what the copy is.
func (ArrivalOrder) Match(c *ArrivalContext) ArrivalMatch {
	if c.Answer != nil {
		return ArrivalMatch{Kind: ArrivalRetry, ReadingID: c.Answer.ReadingID}
	}
	if stored := sameRelayedReception(c); stored != nil {
		return ArrivalMatch{Kind: ArrivalRetry, ReadingID: stored.ReadingID}
	}
	repeated := false
	var settled []*StoredTransmission
	for i := range c.Transmissions {
		stored := &c.Transmissions[i]
		if heardAtAnotherTime(stored, c) {
			repeated = true
			continue
		}
		if stored.Status == TransmissionOpen {
			return ArrivalMatch{Kind: ArrivalJoined, Transmission: stored}
		}
		settled = append(settled, stored)
	}
	for _, stored := range settled {
		if stored.IsAccepted || sameContentAsACopy(stored, c) {
			return ArrivalMatch{Kind: afterDecision(stored, c), Transmission: stored}
		}
	}
	if repeated {
		return ArrivalMatch{Kind: ArrivalRepeat}
	}
	return ArrivalMatch{Kind: ArrivalNew}
}

func sameRelayedReception(c *ArrivalContext) *StoredTransmission {
	if c.StationSessionID != 0 {
		return nil
	}
	for i := range c.Transmissions {
		for _, copy := range c.Transmissions[i].Copies {
			if copy.StationSessionID == nil && bytes.Equal(copy.BsEUI, c.BsEUI) && copy.RxTime == c.RxTime && bytes.Equal(copy.ContentHash, c.ContentHash) {
				return &c.Transmissions[i]
			}
		}
	}
	return nil
}

func sameContentAsACopy(stored *StoredTransmission, c *ArrivalContext) bool {
	for i := range stored.Copies {
		if bytes.Equal(stored.Copies[i].ContentHash, c.ContentHash) {
			return true
		}
	}
	return false
}

func heardAtAnotherTime(stored *StoredTransmission, c *ArrivalContext) bool {
	for i := range stored.Copies {
		if bytes.Equal(stored.Copies[i].BsEUI, c.BsEUI) && stored.Copies[i].RxTime != c.RxTime {
			return true
		}
	}
	return false
}

// afterDecision, for a reading that was accepted: the same content within the late window is one more reception, anything else only a diagnostic.
func afterDecision(stored *StoredTransmission, c *ArrivalContext) ArrivalKind {
	if stored.SettledAt == nil || c.Now.Sub(*stored.SettledAt) > mioty.LateReceptionWindow {
		return ArrivalDiagnostic
	}
	for i := range stored.Copies {
		if stored.Copies[i].IsWinner && bytes.Equal(stored.Copies[i].ContentHash, c.ContentHash) {
			return ArrivalLate
		}
	}
	return ArrivalDiagnostic
}
