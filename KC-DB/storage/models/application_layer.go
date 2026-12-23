package models

// ApplicationSessionKey is the forward secret application session key an
// endpoint's over-the-air attachments have reached (AL 1.1.0 §3.2).
type ApplicationSessionKey struct {
	EndpointID int64
	TenantID   int64
	// AppKeyCheck identifies the application key the key chain started from.
	AppKeyCheck []byte
	AttachCnt   uint32
	SessionKey  []byte `json:"-"`
}

// PacketCounterKind tells which packet counter of a telegram an ApplicationPacketCounter records.
type PacketCounterKind string

// Packet counters a cryptography mode refuses replays by (AL 1.1.0 §3.3, §3.5).
const (
	PacketCounterNetwork     PacketCounterKind = "network"
	PacketCounterApplication PacketCounterKind = "application"
)

// ApplicationPacketCounter is the last packet counter of one kind accepted
// from an endpoint under the key it counts for (AL 1.1.0 §3.3, §3.5).
type ApplicationPacketCounter struct {
	EndpointID int64
	TenantID   int64
	Kind       PacketCounterKind
	// KeyCheck identifies the key the count belongs to: the application key for the application counter,
	// the application session key for the network counter, which an over-the-air attach resets.
	KeyCheck []byte
	// Counter is the full 32-bit counter of the last accepted telegram.
	Counter uint32
	// PacketCnt and RxTime identify the telegram that carried the counter.
	PacketCnt uint32
	RxTime    int64
}
