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

// ApplicationPacketCounter is the last application packet counter accepted
// from an endpoint in an agnosticity mode (AL 1.1.0 §3.5).
type ApplicationPacketCounter struct {
	EndpointID int64
	TenantID   int64
	// AppKeyCheck identifies the application key the counter was accepted under.
	AppKeyCheck  []byte
	AppPacketCnt uint32
	// PacketCnt and RxTime identify the telegram that carried the counter.
	PacketCnt uint32
	RxTime    int64
}
