package models

import "github.com/google/uuid"

// DecodeHistorySource names the table a stored uplink is counted in.
type DecodeHistorySource string

// Tables that hold stored uplinks. An archived uplink is in both until the
// main table is purged.
const (
	DecodeHistoryMessages DecodeHistorySource = "messages"
	DecodeHistoryArchive  DecodeHistorySource = "messages_archive"
)

// DecodeHistoryCount is how many stored uplinks of one owner share a decoding
// outcome. Format and OrganizationID are nil when the uplink carries none;
// HasVersion says the blueprint version that decoded it is on record.
type DecodeHistoryCount struct {
	Source         DecodeHistorySource `db:"source"`
	OrganizationID *uuid.UUID          `db:"org_uuid"`
	Status         string              `db:"decode_status"`
	Format         *int16              `db:"format"`
	HasVersion     bool                `db:"has_version"`
	Count          int64               `db:"uplinks"`
}
