package devicereport

import (
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
)

type lineType struct {
	Type string `json:"type"`
}

func (r *exportReader) accept(number int, raw []byte) error {
	var head lineType
	if err := json.Unmarshal(raw, &head); err != nil {
		return fmt.Errorf(errFmtLineMalformed, ErrExportMalformed, number, err)
	}
	if r.ended {
		return fmt.Errorf(errFmtIncomplete, ErrExportMalformed, errMsgLineAfterEnd)
	}
	if number == 1 && head.Type == lineHeader {
		if err := r.refuseUnknownVersion(raw); err != nil {
			return err
		}
	}
	if number == 1 && head.Type != lineHeader {
		return fmt.Errorf(errFmtIncomplete, ErrExportIncomplete, errMsgHeaderNotFirst)
	}
	handler, known := r.handlers()[head.Type]
	if !known {
		return fmt.Errorf(errFmtUnknownLineType, ErrExportMalformed, number, head.Type)
	}
	if err := handler(raw); err != nil {
		return fmt.Errorf(errFmtLineMalformed, ErrExportMalformed, number, err)
	}
	if head.Type != lineHeader && head.Type != lineEnd {
		r.counted[head.Type]++
	}
	return nil
}

func decode[T any](raw []byte, use func(T)) error {
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	use(value)
	return nil
}

func (r *exportReader) handlers() map[string]func([]byte) error {
	s := r.snapshot
	return map[string]func([]byte) error{
		lineHeader: func(raw []byte) error {
			return decode(raw, func(h Header) { s.Header = h })
		},
		lineColumn: func(raw []byte) error {
			return decode(raw, func(a Availability) { s.Columns[a.Name] = a.Available })
		},
		lineTable: func(raw []byte) error {
			return decode(raw, func(a Availability) { s.Tables[a.Name] = a })
		},
		lineTenant: func(raw []byte) error {
			return decode(raw, func(t Tenant) { s.Tenants[t.ID] = t })
		},
		lineDeviceModel: func(raw []byte) error {
			return decode(raw, func(m struct {
				ID uuid.UUID `json:"id"`
			}) {
				s.Models[m.ID] = true
			})
		},
		lineBlueprint: func(raw []byte) error {
			return decode(raw, func(b Blueprint) { s.Blueprints = append(s.Blueprints, b) })
		},
		lineEndpoint: func(raw []byte) error {
			return decode(raw, func(e EndpointRow) { s.Endpoints = append(s.Endpoints, e) })
		},
		lineCounter: func(raw []byte) error {
			return decode(raw, func(c CounterRow) { s.Counters[c.EndpointID] = append(s.Counters[c.EndpointID], c) })
		},
		lineTraffic: func(raw []byte) error {
			return decode(raw, func(t TrafficRow) { s.Traffic[t.EndpointID] = t })
		},
		lineCommands: func(raw []byte) error {
			return decode(raw, func(c CommandRow) { s.Commands[c.EndpointID] = c })
		},
		lineStations: func(raw []byte) error {
			return decode(raw, func(c StationRow) { s.Stations[c.TenantID] = c })
		},
		lineCenter: func(raw []byte) error {
			return decode(raw, func(c CenterRow) { s.Centers[c.TenantID] = append(s.Centers[c.TenantID], c) })
		},
		lineHolds: func(raw []byte) error {
			return decode(raw, func(h HoldsRow) { s.Holds[h.TenantID] = h })
		},
		lineEnd: func(raw []byte) error {
			if s.Header.FormatVersion != ExportFormatVersion {
				return fmt.Errorf(errFmtExportVersion, ErrExportVersion, s.Header.FormatVersion, ExportFormatVersion)
			}
			return decode(raw, func(e struct {
				Counts map[string]int64 `json:"counts"`
			}) {
				r.declared = e.Counts
				r.ended = true
			})
		},
	}
}

func (r *exportReader) refuseUnknownVersion(raw []byte) error {
	var header Header
	if err := json.Unmarshal(raw, &header); err != nil {
		return fmt.Errorf(errFmtLineMalformed, ErrExportMalformed, 1, err)
	}
	if header.FormatVersion != ExportFormatVersion {
		return fmt.Errorf(errFmtExportVersion, ErrExportVersion, header.FormatVersion, ExportFormatVersion)
	}
	return nil
}
