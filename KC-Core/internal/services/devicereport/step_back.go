package devicereport

import (
	"fmt"
	"slices"
)

func holdsOf(h HoldsRow) HoldsReport {
	return HoldsReport{
		OpenJoins: h.OpenJoins, OpenTransmissions: h.OpenTransmissions, WaitingAcknowledgments: h.WaitingAcknowledgments,
		UncompletedStationResults: h.UncompletedStationResults, UsedNetworkCounters: h.UsedNetworkCounters,
		ProtectedCommandsSent: h.ProtectedCommandsSent, OpenAttempts: h.OpenAttempts,
	}
}

func availability(s *Snapshot) (unavailable, counted []string) {
	for name, present := range s.Columns {
		if !present {
			unavailable = append(unavailable, name)
		}
	}
	for name, table := range s.Tables {
		switch {
		case !table.Available:
			unavailable = append(unavailable, name)
		case !classifiedTables[name] && table.Rows != nil:
			counted = append(counted, fmt.Sprintf(otherTableFmt, name, *table.Rows))
		}
	}
	slices.Sort(unavailable)
	slices.Sort(counted)
	return unavailable, counted
}

// classifiedTables are the optional tables this version of the report reads the content of.
var classifiedTables = map[string]bool{tableApplicationCounters: true}

const otherTableFmt = "%s: %d rows, contents not classified by this version"
