package bssci

import (
	"context"
	"sync"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

type droppedUplinkKey struct{ bsEUI, epEUI uint64 }

// droppedUplinkTally holds a pair's drops since its last report; a never
// reported pair has a zero reportedAt.
type droppedUplinkTally struct {
	firstSeen, lastSeen, reportedAt time.Time
	count                           int
}

// droppedUplinkReport is one station event about an endpoint's dropped uplinks.
type droppedUplinkReport struct {
	key                 droppedUplinkKey
	tenantID            int64
	count               int
	firstSeen, lastSeen time.Time
}

// droppedUplinkStation is one station's counted pairs, its event budget in
// the current window, and the drops of evicted pairs it could not report and
// has not logged yet.
type droppedUplinkStation struct {
	bsEUI       uint64
	tenantID    int64
	pairs       map[uint64]*droppedUplinkTally
	windowStart time.Time
	events      int
	discards    droppedUplinkDiscard
	loggedAt    time.Time
}

// droppedUplinkDiscard sums the drops of a station's evicted pairs that its
// spent event budget could not report.
type droppedUplinkDiscard struct {
	bsEUI uint64
	pairs int
	drops int
}

// droppedUplinkReports counts the uplinks dropped per station and endpoint
// and reports a pair at once, then at most once per window, so an operator
// sees the endpoint without one event per uplink. Each station holds a bounded
// share of the pairs and a bounded number of events per window; a report the
// budget holds back stays counted on its pair for the next one. A station left
// without pairs is forgotten once its windows end.
type droppedUplinkReports struct {
	mu       sync.Mutex
	stations map[uint64]*droppedUplinkStation
	pairs    int
	sweptAt  time.Time
}

// droppedUplinkOutcome is what one noted drop leaves to report: the reports
// due now and, at most once per station and window, the drops of evicted pairs
// a spent station budget could not report.
type droppedUplinkOutcome struct {
	reports   []droppedUplinkReport
	discarded []droppedUplinkDiscard
}

// note counts one dropped uplink heard by a station of tenantID and returns the
// reports now due: the pair's own and the final report of a pair evicted to
// make room for it.
func (r *droppedUplinkReports) note(key droppedUplinkKey, tenantID int64, now time.Time) droppedUplinkOutcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stations == nil {
		r.stations = make(map[uint64]*droppedUplinkStation)
	}
	var outcome droppedUplinkOutcome
	r.sweep(now, &outcome)
	station := r.station(key.bsEUI)
	station.tenantID = tenantID
	tally, known := station.pairs[key.epEUI]
	if !known {
		r.makeRoom(station, now, &outcome)
		tally = &droppedUplinkTally{}
		station.pairs[key.epEUI] = tally
		r.pairs++
	}
	if tally.count == 0 {
		tally.firstSeen = now
	}
	tally.count++
	tally.lastSeen = now
	if !tally.reportedAt.IsZero() && now.Sub(tally.reportedAt) < droppedUplinkReportWindow {
		return outcome
	}
	if report, ok := station.report(key.epEUI, tally, now); ok {
		outcome.reports = append(outcome.reports, report)
	}
	return outcome
}

func (r *droppedUplinkReports) station(bsEUI uint64) *droppedUplinkStation {
	station, ok := r.stations[bsEUI]
	if !ok {
		station = &droppedUplinkStation{bsEUI: bsEUI, pairs: make(map[uint64]*droppedUplinkTally)}
		r.stations[bsEUI] = station
	}
	return station
}

// sweep forgets, at most once per window, the stations left without pairs
// whose windows have ended, logging the discards they still held.
func (r *droppedUplinkReports) sweep(now time.Time, outcome *droppedUplinkOutcome) {
	if now.Sub(r.sweptAt) < droppedUplinkReportWindow {
		return
	}
	r.sweptAt = now
	for bsEUI, station := range r.stations {
		if len(station.pairs) > 0 || !station.windowsEnded(now) {
			continue
		}
		station.flushDiscards(now, outcome)
		delete(r.stations, bsEUI)
	}
}

// makeRoom evicts one pair when the station has used its share or the table
// is full: from the station itself, else from the station holding the most
// pairs, so no station can lock another out of the table.
func (r *droppedUplinkReports) makeRoom(station *droppedUplinkStation, now time.Time, outcome *droppedUplinkOutcome) {
	victimStation := station
	switch {
	case len(station.pairs) >= maxDroppedUplinkPairsPerStation:
	case r.pairs >= maxDroppedUplinkPairs:
		victimStation = r.largestStation()
	default:
		return
	}
	r.evict(victimStation, now, outcome)
}

func (r *droppedUplinkReports) largestStation() *droppedUplinkStation {
	var largest *droppedUplinkStation
	for _, candidate := range r.stations {
		if largest == nil || len(candidate.pairs) > len(largest.pairs) {
			largest = candidate
		}
	}
	return largest
}

// evict forgets the station's pair reported longest ago, preferring one with
// nothing pending, and flushes the drops it still held into a final report;
// with the station's budget spent they are added to its discards instead.
func (r *droppedUplinkReports) evict(station *droppedUplinkStation, now time.Time, outcome *droppedUplinkOutcome) {
	var (
		victim uint64
		chosen *droppedUplinkTally
	)
	for ep, tally := range station.pairs {
		if chosen == nil || evictsBefore(tally, chosen) {
			victim, chosen = ep, tally
		}
	}
	if chosen == nil {
		return
	}
	delete(station.pairs, victim)
	r.pairs--
	if chosen.count == 0 {
		return
	}
	if report, ok := station.report(victim, chosen, now); ok {
		outcome.reports = append(outcome.reports, report)
		return
	}
	station.discards.pairs++
	station.discards.drops += chosen.count
	if now.Sub(station.loggedAt) >= droppedUplinkReportWindow {
		station.flushDiscards(now, outcome)
	}
}

// evictsBefore orders eviction candidates: nothing pending first, then the
// oldest last report.
func evictsBefore(a, b *droppedUplinkTally) bool {
	if (a.count == 0) != (b.count == 0) {
		return a.count == 0
	}
	return a.reportedAt.Before(b.reportedAt)
}

// windowsEnded reports whether the station's event window and its discard
// log window are both over, so forgetting it frees no budget early.
func (s *droppedUplinkStation) windowsEnded(now time.Time) bool {
	return now.Sub(s.windowStart) >= droppedUplinkReportWindow && now.Sub(s.loggedAt) >= droppedUplinkReportWindow
}

// flushDiscards moves the station's unlogged discards into the outcome.
func (s *droppedUplinkStation) flushDiscards(now time.Time, outcome *droppedUplinkOutcome) {
	if s.discards.pairs == 0 {
		return
	}
	s.discards.bsEUI = s.bsEUI
	outcome.discarded = append(outcome.discarded, s.discards)
	s.discards, s.loggedAt = droppedUplinkDiscard{}, now
}

// report spends one event of the station's window on the pair's drops; with
// the budget spent the drops stay on the pair for its next report.
func (s *droppedUplinkStation) report(epEUI uint64, tally *droppedUplinkTally, now time.Time) (droppedUplinkReport, bool) {
	if now.Sub(s.windowStart) >= droppedUplinkReportWindow {
		s.windowStart = now
		s.events = 0
	}
	if s.events >= maxDroppedUplinkEventsPerStation {
		return droppedUplinkReport{}, false
	}
	s.events++
	report := droppedUplinkReport{key: droppedUplinkKey{s.bsEUI, epEUI}, tenantID: s.tenantID, count: tally.count, firstSeen: tally.firstSeen, lastSeen: tally.lastSeen}
	*tally = droppedUplinkTally{reportedAt: now}
	return report, true
}

// dropUplink answers an uplink no organization can receive with ulDataRsp, so
// the station does not retry it, and reports the endpoint on the station.
func (s *Server) dropUplink(ctx context.Context, session *Session, opID int64, epEUI uint64) error {
	s.logger.DebugContext(ctx, LogBSSCIUnregisteredUplinkDropped,
		logger.FieldBsEui, session.BaseStationEUI,
		logger.FieldEpEuiSnake, epEUI)
	outcome := s.droppedUplinks.note(droppedUplinkKey{session.BaseStationEUI, epEUI}, resolvedTenant(session, s.tenantID), s.clock.Now())
	for _, report := range outcome.reports {
		s.recordDroppedUplinkReport(ctx, report)
	}
	for _, lost := range outcome.discarded {
		s.logger.WarnContext(ctx, LogBSSCIDroppedUplinkTallyDiscarded,
			logger.FieldBsEui, lost.bsEUI,
			logger.FieldTotalEndpoints, lost.pairs,
			logger.FieldCount, lost.drops)
	}
	return s.sendMessage(session, map[string]interface{}{
		"command": mioty.CmdULDataResponse,
		"opId":    opID,
	})
}

func (s *Server) recordDroppedUplinkReport(ctx context.Context, report droppedUplinkReport) {
	s.recordStationEvent(pkgcontext.WithTenantID(ctx, report.tenantID), report.key.bsEUI, models.EventTypeEndpointUplinkUnregistered, report.lastSeen,
		map[string]interface{}{
			models.EventDetailKeyEpEui:     mioty.FormatEUI64(report.key.epEUI),
			models.EventDetailKeyCount:     report.count,
			models.EventDetailKeyFirstSeen: report.firstSeen.UTC().Format(time.RFC3339Nano),
			models.EventDetailKeyLastSeen:  report.lastSeen.UTC().Format(time.RFC3339Nano),
		})
}
