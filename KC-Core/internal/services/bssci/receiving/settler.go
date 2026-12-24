package receiving

import (
	"errors"
	"sort"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/protection"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// Settler decides one transmission at its deadline: it drops invalid copies,
// rechecks each copy and its counter, and chooses the winner (a valid
// signature, then the owner's own station, then the first to arrive).
type Settler struct {
	channels []models.DeliveryChannel
}

// NewSettler creates the settler; channels are the deliveries each reading is queued for.
func NewSettler(channels []models.DeliveryChannel) *Settler {
	return &Settler{channels: channels}
}

// Decide returns what the reading is and what it uses up.
func (s *Settler) Decide(in *models.SettlementInput) (*models.SettlementPlan, error) {
	if in.Transmission.EndpointRemoved() {
		return &models.SettlementPlan{Status: models.TransmissionUnresolved, Reason: mioty.WithheldOwnerChanged}, nil
	}
	plan := &models.SettlementPlan{Status: models.TransmissionSettled, Withheld: map[int64]string{}, Channels: s.queueChannels(in)}
	number := uint32(in.Transmission.PacketCnt) //nolint:gosec // G115: stored from the 32-bit counter of the frame
	moved := in.Endpoint.SetupNumber != in.Transmission.SetupNumber || in.Endpoint.SessionNumber != in.Transmission.SessionNumber

	ranked := rank(in.Candidates)
	var noValues *models.Candidate
	joinEnded := false
	for i := range ranked {
		candidate := &ranked[i]
		plan.SignatureChecked = plan.SignatureChecked || candidate.CheckStatus == models.CheckValidSignature || candidate.CheckStatus == models.CheckInvalidSignature
		reason := withheldReason(candidate, in.Endpoint.UnprotectedPolicy)
		switch {
		case candidate.CheckStatus == models.CheckInvalidSignature:
			plan.Withheld[candidate.ID] = mioty.WithheldInvalidSignature
			continue
		case !joinStands(in, candidate):
			plan.Withheld[candidate.ID] = mioty.WithheldOldSessionNoProof
			joinEnded = true
			continue
		case reason != "":
			if noValues == nil {
				noValues = candidate
				plan.Withheld[candidate.ID] = reason
			}
			continue
		case moved && candidate.CheckStatus != models.CheckValidSignature:
			plan.Withheld[candidate.ID] = mioty.WithheldOldSessionNoProof
			continue
		}
		uses, reused, err := counterUses(in, candidate, number)
		if err != nil {
			plan.Withheld[candidate.ID] = counterReason(err)
			continue
		}
		plan.WinnerID, plan.HasValues, plan.Uses, plan.NumberReused = candidate.ID, hasValues(candidate), uses, reused
		plan.ValidSignature = candidate.CheckStatus == models.CheckValidSignature
		plan.Acknowledges = candidate.IsDlAck && number > 0 && !moved
		delete(plan.Withheld, candidate.ID)
		if !plan.HasValues {
			plan.Reason = reasonOf(candidate)
			plan.Uses, plan.Acknowledges, plan.NumberReused = nil, false, false
			return plan, nil
		}
		if opensSession(in, candidate) {
			plan.CompletesJoinID = *candidate.ProvenJoinID
		}
		return plan, nil
	}
	if noValues != nil && !moved {
		plan.WinnerID, plan.Reason = noValues.ID, plan.Withheld[noValues.ID]
		plan.WithholdsData = true
		plan.Channels = withoutChannel(plan.Channels, models.DeliveryChannelSCACI)
		delete(plan.Withheld, noValues.ID)
		return plan, nil
	}
	if moved {
		plan.Status, plan.Reason = models.TransmissionUnresolved, mioty.WithheldOwnerChanged
		if joinEnded {
			plan.Reason = mioty.WithheldOldSessionNoProof
		}
		return plan, nil
	}
	plan.Reason = firstReason(plan.Withheld)
	return plan, nil
}

// joinStands is false for a copy that proves a join which was cancelled or replaced: its session never opened.
func joinStands(in *models.SettlementInput, c *models.Candidate) bool {
	if c.ProvenJoinID == nil {
		return true
	}
	status := in.Joins[*c.ProvenJoinID]
	return status == models.JoinReserved || status == models.JoinCompleted
}

// opensSession is true for a copy whose reserved join has not opened the session yet: its counters start empty.
func opensSession(in *models.SettlementInput, c *models.Candidate) bool {
	return c.ProvenJoinID != nil && in.Joins[*c.ProvenJoinID] == models.JoinReserved
}

func withoutChannel(channels []models.DeliveryChannel, drop models.DeliveryChannel) []models.DeliveryChannel {
	kept := make([]models.DeliveryChannel, 0, len(channels))
	for _, channel := range channels {
		if channel != drop {
			kept = append(kept, channel)
		}
	}
	return kept
}

func (s *Settler) queueChannels(in *models.SettlementInput) []models.DeliveryChannel {
	channels := make([]models.DeliveryChannel, 0, len(s.channels))
	for _, channel := range s.channels {
		if channel == models.DeliveryChannelMQTT && in.Transmission.OrgUUID == nil {
			continue
		}
		channels = append(channels, channel)
	}
	return channels
}

// rank orders the copies: a valid signature first, then the own station, then the first to arrive.
func rank(candidates []models.Candidate) []models.Candidate {
	ranked := append([]models.Candidate(nil), candidates...)
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := &ranked[i], &ranked[j]
		if a.CheckStatus != b.CheckStatus && (a.CheckStatus == models.CheckValidSignature || b.CheckStatus == models.CheckValidSignature) {
			return a.CheckStatus == models.CheckValidSignature
		}
		if a.IsOwnStation != b.IsOwnStation {
			return a.IsOwnStation
		}
		if !a.ArrivedAt.Equal(b.ArrivedAt) {
			return a.ArrivedAt.Before(b.ArrivedAt)
		}
		return a.ID < b.ID
	})
	return ranked
}

// withheldReason is why a copy gives no values; empty when it gives them.
func withheldReason(c *models.Candidate, policy string) string {
	switch {
	case c.WithheldReason != nil && *c.WithheldReason != "":
		return *c.WithheldReason
	case c.CheckStatus == models.CheckUnreadable:
		return mioty.WithheldUnreadable
	case c.CheckStatus == models.CheckUnsigned && len(c.UserData) > 0 && !deliversUnprotected(policy):
		return mioty.WithheldUnprotected
	}
	return ""
}

// deliversUnprotected asks the one protection rule whether the approved policy lets unprotected data through.
func deliversUnprotected(policy string) bool {
	approved := models.UnprotectedPolicy(policy)
	return protection.Admit(false, false, &approved)
}

// hasValues is false for a copy whose content could not be decoded.
func hasValues(c *models.Candidate) bool {
	return c.DecodeStatus == nil || *c.DecodeStatus != mioty.DecodeStatusFailed
}

func reasonOf(c *models.Candidate) string {
	if c.DecodeErrorCode != nil {
		return *c.DecodeErrorCode
	}
	return mioty.WithheldUnreadable
}

// counterUses rechecks the counters of a protected copy and returns what the reading uses up.
func counterUses(in *models.SettlementInput, c *models.Candidate, number uint32) ([]models.CounterUse, bool, error) {
	network := NewNetworkCounter(in.Network, in.NetworkUsed)
	if opensSession(in, c) {
		network = NewNetworkCounter(models.CounterState{}, nil)
	}
	if c.CheckStatus != models.CheckValidSignature {
		return []models.CounterUse{{Kind: models.PacketCounterNetwork, Counter: number}}, network.Used(number), nil
	}
	if c.ApplicationCounter != nil {
		counter := uint32(*c.ApplicationCounter) //nolint:gosec // G115: stored from the 32-bit counter of the check
		if err := NewApplicationCounter(applicationState(in.Applications, c.ApplicationKeyCheck)).Accept(counter); err != nil {
			return nil, false, err
		}
		return []models.CounterUse{{Kind: models.PacketCounterApplication, Counter: counter, KeyCheck: c.ApplicationKeyCheck}}, false, nil
	}
	if err := network.Accept(number); err != nil {
		return nil, false, err
	}
	return []models.CounterUse{{Kind: models.PacketCounterNetwork, Counter: number}}, false, nil
}

func applicationState(states []models.CounterState, keyCheck []byte) *models.CounterState {
	for i := range states {
		if string(states[i].KeyCheck) == string(keyCheck) {
			return &states[i]
		}
	}
	return nil
}

func counterReason(err error) string {
	switch {
	case errors.Is(err, ErrHistoryUnknown):
		return mioty.WithheldHistoryUnknown
	case errors.Is(err, ErrNumberBelowRecord):
		return mioty.WithheldBelowHistory
	}
	return mioty.WithheldNumberUsed
}

func firstReason(withheld map[int64]string) string {
	var first int64
	for id := range withheld {
		if first == 0 || id < first {
			first = id
		}
	}
	return withheld[first]
}
