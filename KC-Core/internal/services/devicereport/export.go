package devicereport

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
)

// Header describes the database the export was read from.
type Header struct {
	FormatVersion int       `json:"format_version"`
	SchemaVersion int64     `json:"schema_version"`
	SchemaDirty   bool      `json:"schema_dirty"`
	ExportedAt    time.Time `json:"exported_at"`
}

// Availability is whether this version of the schema has a column or table.
type Availability struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Rows      *int64 `json:"rows"`
}

// Tenant is a company.
type Tenant struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	SnapshotOnly *bool  `json:"snapshot_only"`
}

// Blueprint is a payload definition of the catalog.
type Blueprint struct {
	ID            uuid.UUID       `json:"id"`
	DeviceModelID uuid.UUID       `json:"device_model_id"`
	TenantID      *int64          `json:"tenant_id"`
	IsSystem      bool            `json:"is_system"`
	Version       string          `json:"version"`
	TypeEUI       string          `json:"type_eui"`
	IsDefault     bool            `json:"is_default"`
	CreatedAt     time.Time       `json:"created_at"`
	Spec          json.RawMessage `json:"spec"`
}

// EndpointRow is what the export knows about one device; key bytes are never part of it.
type EndpointRow struct {
	ID                   int64           `json:"id"`
	TenantID             int64           `json:"tenant_id"`
	OwnerTenantID        *int64          `json:"owner_tenant_id"`
	EUI                  string          `json:"eui"`
	Name                 string          `json:"name"`
	Bidi                 bool            `json:"bidi"`
	PreAttach            bool            `json:"pre_attach"`
	TypeEUI              *string         `json:"type_eui"`
	DeviceModelID        *uuid.UUID      `json:"device_model_id"`
	Snapshot             json.RawMessage `json:"snapshot"`
	NetworkKeyStored     bool            `json:"network_key_stored"`
	ApplicationKeyStored bool            `json:"application_key_stored"`
	RadioAttach          bool            `json:"radio_attach"`
	ActiveSessions       int64           `json:"active_sessions"`
	Status               string          `json:"ep_status"`
	HasJoinedSession     bool            `json:"has_joined_session"`
	SetupNumber          *int64          `json:"setup_number"`
	SessionNumber        *int64          `json:"session_number"`
	ApplicationKeyStatus *string         `json:"application_key_status"`
	RulesStatus          *string         `json:"rules_status"`
}

// CounterRow is the last accepted packet counter of one kind; its check value is never exported.
type CounterRow struct {
	EndpointID int64  `json:"endpoint_id"`
	Kind       string `json:"kind"`
	Counter    int64  `json:"counter"`
	PacketCnt  int64  `json:"packet_cnt"`
	RxTime     int64  `json:"rx_time"`
}

// TrafficRow counts the stored readings of a device; no reading content is exported.
type TrafficRow struct {
	EndpointID         int64    `json:"endpoint_id"`
	Readings           int64    `json:"readings"`
	ArchivedReadings   int64    `json:"archived_readings"`
	OtherCopies        int64    `json:"other_copies"`
	FirstRxNs          int64    `json:"first_rx_ns"`
	LastRxNs           int64    `json:"last_rx_ns"`
	MedianGapNs        *float64 `json:"median_gap_ns"`
	ShortestGapNs      *int64   `json:"shortest_gap_ns"`
	PeakPerMinute      int64    `json:"peak_per_minute"`
	LatestPacketCnt    *int64   `json:"latest_packet_cnt"`
	LatestRxTime       *int64   `json:"latest_rx_time"`
	LatestDecodeStatus *string  `json:"latest_decode_status"`
	LatestFormat       *int64   `json:"latest_format"`
}

// neverHeard is true only when no message of the device is stored in any form.
func (t TrafficRow) neverHeard() bool { return t.Readings+t.ArchivedReadings+t.OtherCopies == 0 }

// CommandRow counts the open commands of a device by where they are.
type CommandRow struct {
	EndpointID       int64 `json:"endpoint_id"`
	WaitingInServer  int64 `json:"waiting_in_server"`
	Reserved         int64 `json:"reserved"`
	HeldByStation    int64 `json:"held_by_station"`
	Uncertain        int64 `json:"uncertain"`
	BeingSent        int64 `json:"being_sent"`
	AtOfflineStation int64 `json:"at_offline_station"`
}

// StationRow counts a company's base stations.
type StationRow struct {
	TenantID int64 `json:"tenant_id"`
	Total    int64 `json:"total"`
	Online   int64 `json:"online"`
}

// CenterRow is an application center of a company, as its latest session shows it.
type CenterRow struct {
	TenantID       int64      `json:"tenant_id"`
	EUI            string     `json:"eui"`
	Status         string     `json:"status"`
	ConnectedAt    *time.Time `json:"connected_at"`
	LastHeartbeat  *time.Time `json:"last_heartbeat"`
	DisconnectedAt *time.Time `json:"disconnected_at"`
}

// HoldsRow counts what keeps the older version from stepping back, per owning company; a nil count is a table this schema does not have.
type HoldsRow struct {
	TenantID                  int64  `json:"tenant_id"`
	OpenJoins                 *int64 `json:"open_joins"`
	OpenTransmissions         *int64 `json:"open_transmissions"`
	WaitingAcknowledgments    *int64 `json:"waiting_acknowledgments"`
	UncompletedStationResults *int64 `json:"uncompleted_station_results"`
	UsedNetworkCounters       *int64 `json:"used_network_counters"`
	ProtectedCommandsSent     *int64 `json:"protected_commands_sent"`
	OpenAttempts              *int64 `json:"open_attempts"`
}

// Snapshot is a complete, verified export; nothing in it changes after it was read.
type Snapshot struct {
	Header     Header
	Columns    map[string]bool
	Tables     map[string]Availability
	Tenants    map[int64]Tenant
	Models     map[uuid.UUID]bool
	Blueprints []Blueprint
	Endpoints  []EndpointRow
	Counters   map[int64][]CounterRow
	Traffic    map[int64]TrafficRow
	Commands   map[int64]CommandRow
	Stations   map[int64]StationRow
	Centers    map[int64][]CenterRow
	Holds      map[int64]HoldsRow
}

// ColumnAvailable reports whether the schema the export came from has the column.
func (s *Snapshot) ColumnAvailable(name string) bool { return s.Columns[name] }

type exportReader struct {
	snapshot *Snapshot
	counted  map[string]int64
	declared map[string]int64
	ended    bool
}

// ReadExport reads and verifies an export: the format version must be known,
// the end line must be there and its counts must match what was read.
func ReadExport(in io.Reader) (*Snapshot, error) {
	reader := &exportReader{
		snapshot: &Snapshot{
			Columns: map[string]bool{}, Tables: map[string]Availability{}, Tenants: map[int64]Tenant{},
			Models: map[uuid.UUID]bool{}, Counters: map[int64][]CounterRow{}, Traffic: map[int64]TrafficRow{},
			Commands: map[int64]CommandRow{}, Stations: map[int64]StationRow{}, Centers: map[int64][]CenterRow{},
			Holds: map[int64]HoldsRow{},
		},
		counted: map[string]int64{},
	}
	buffered := bufio.NewReaderSize(in, bufio.MaxScanTokenSize)
	for number := 1; ; number++ {
		line, err := readLine(buffered)
		if line != nil {
			if err := reader.accept(number, line); err != nil {
				return nil, err
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return reader.finish()
}

func readLine(in *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := in.ReadBytes('\n')
		line = append(line, chunk...)
		if len(line) > exportLineMaxBytes {
			return nil, fmt.Errorf(errFmtLineTooLong, ErrExportMalformed, exportLineMaxBytes)
		}
		if err != nil {
			if len(trimLine(line)) == 0 {
				return nil, err
			}
			return trimLine(line), err
		}
		if len(trimLine(line)) > 0 {
			return trimLine(line), nil
		}
		line = line[:0]
	}
}

func trimLine(line []byte) []byte {
	for len(line) > 0 && (line[len(line)-1] == '\n' || line[len(line)-1] == '\r' || line[len(line)-1] == ' ') {
		line = line[:len(line)-1]
	}
	return line
}

func (r *exportReader) finish() (*Snapshot, error) {
	if r.snapshot.Header.FormatVersion != 0 && r.snapshot.Header.FormatVersion != ExportFormatVersion {
		return nil, fmt.Errorf(errFmtExportVersion, ErrExportVersion, r.snapshot.Header.FormatVersion, ExportFormatVersion)
	}
	if r.snapshot.Header.FormatVersion == 0 {
		return nil, fmt.Errorf(errFmtIncomplete, ErrExportIncomplete, errMsgNoHeader)
	}
	if !r.ended {
		return nil, fmt.Errorf(errFmtIncomplete, ErrExportIncomplete, errMsgNoEnd)
	}
	for lineType, declared := range r.declared {
		if r.counted[lineType] != declared {
			return nil, fmt.Errorf(errFmtCountMismatch, ErrExportIncomplete, lineType, declared, r.counted[lineType])
		}
	}
	return r.snapshot, nil
}
