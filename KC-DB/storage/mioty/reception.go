package mioty

import "context"

// ReceptionAt is the reception of the message by the base station, one of
// the SCACI §3.8.1 baseStations; ok is false when that station did not
// receive it.
func (m *ULDataMessage) ReceptionAt(bsEui uint64) (*BaseStationReception, bool) {
	for i := range m.BaseStations {
		if m.BaseStations[i].BsEui == bsEui {
			return &m.BaseStations[i], true
		}
	}
	return nil, false
}

type everyReceptionKey struct{}

// WithEveryReception marks a read as the system administrator's, whose
// signal figures count every station's reception and not only the
// stations of the tenant the figures are for.
func WithEveryReception(ctx context.Context) context.Context {
	return context.WithValue(ctx, everyReceptionKey{}, true)
}

// EveryReception reports whether the read counts every station's reception.
func EveryReception(ctx context.Context) bool {
	every, _ := ctx.Value(everyReceptionKey{}).(bool)
	return every
}
