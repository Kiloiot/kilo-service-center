package devicereport

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

const (
	testModel  = "11111111-1111-1111-1111-111111111111"
	testTypeID = "70b3d5670000aaaa"
)

type exportBuilder struct {
	t      *testing.T
	lines  []map[string]any
	counts map[string]int
}

func newExport(t *testing.T, formatVersion int) *exportBuilder {
	b := &exportBuilder{t: t, counts: map[string]int{}}
	b.lines = append(b.lines, map[string]any{"type": "header", "format_version": formatVersion, "schema_version": 202,
		"schema_dirty": false, "exported_at": "2026-12-24T01:00:00Z"})
	return b
}

func (b *exportBuilder) add(kind string, fields map[string]any) *exportBuilder {
	fields["type"] = kind
	b.lines = append(b.lines, fields)
	b.counts[kind]++
	return b
}

func (b *exportBuilder) baseline() *exportBuilder {
	for _, c := range []string{"endpoints.setup_number", "endpoints.session_number", "endpoints.application_key_status", "endpoints.rules_status", "tenants.is_snapshot_only_decoding"} {
		b.add("column", map[string]any{"name": c, "available": true})
	}
	rows := int64(0)
	b.add("table", map[string]any{"name": tableApplicationCounters, "available": true, "rows": rows})
	b.add("table", map[string]any{"name": "pending_joins", "available": false})
	b.add("tenant", map[string]any{"id": 1, "name": "Acme", "snapshot_only": false})
	b.add("device_model", map[string]any{"id": testModel})
	return b
}

func (b *exportBuilder) blueprint(crypto string) *exportBuilder {
	spec := fmt.Sprintf(`{"version":"1.0.0","typeEui":%q,"uplink":[{"id":1,"name":"reading","crypto":%s,"payload":[{"name":"v","size":8,"type":"uint"}]}]}`, testTypeID, crypto)
	return b.add("blueprint", map[string]any{"id": uuid.NewString(), "device_model_id": testModel, "tenant_id": nil, "is_system": true,
		"version": "1.0.0", "type_eui": testTypeID, "is_default": true, "created_at": "2026-01-01T00:00:00Z", "spec": json.RawMessage(spec)})
}

func (b *exportBuilder) endpoint(id int64, eui string, extra map[string]any) *exportBuilder {
	fields := map[string]any{"id": id, "tenant_id": 1, "owner_tenant_id": 1, "eui": eui, "name": "device " + eui, "bidi": true,
		"pre_attach": true, "type_eui": testTypeID, "device_model_id": testModel, "network_key_stored": true, "application_key_stored": true,
		"radio_attach": false, "snapshot": nil, "active_sessions": 0, "setup_number": 1, "session_number": 0, "application_key_status": "ready", "rules_status": "previous"}
	for k, v := range extra {
		fields[k] = v
	}
	return b.add("endpoint", fields)
}

func (b *exportBuilder) text(withEnd bool) string {
	var out strings.Builder
	for _, line := range b.lines {
		raw, err := json.Marshal(line)
		require.NoError(b.t, err)
		out.Write(raw)
		out.WriteString("\n")
	}
	if withEnd {
		counts := map[string]int{}
		for k, v := range b.counts {
			counts[k] = v
		}
		raw, err := json.Marshal(map[string]any{"type": "end", "counts": counts})
		require.NoError(b.t, err)
		out.Write(raw)
		out.WriteString("\n")
	}
	return out.String()
}

func (b *exportBuilder) report() *Report {
	b.t.Helper()
	snapshot, err := ReadExport(strings.NewReader(b.text(true)))
	require.NoError(b.t, err)
	report, err := Build(b.t.Context(), snapshot)
	require.NoError(b.t, err)
	return report
}

func deviceByEUI(t *testing.T, r *Report, eui string) DeviceReport {
	t.Helper()
	for _, d := range r.Devices {
		if d.EUI == eui {
			return d
		}
	}
	require.FailNow(t, "device not in report", eui)
	return DeviceReport{}
}
