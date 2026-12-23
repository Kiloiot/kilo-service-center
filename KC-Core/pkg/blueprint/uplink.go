package blueprint

// Uplink identifies the received telegram a payload arrived in; a protected
// payload is opened with its endpoint's keys and counters (AL 1.1.0 §3).
type Uplink struct {
	TenantID   int64
	EndpointID int64
	EpEUI      uint64
	// PacketCnt is the network packet counter (AL 1.1.0 §3.3).
	PacketCnt uint32
	// RxTime is the radio reception time, Unix UTC nanoseconds.
	RxTime int64
}

// ApplicationSession is the application session key a protected payload is opened with.
type ApplicationSession struct {
	Key []byte
	// AppKeyCheck identifies the application key the session derives from.
	AppKeyCheck []byte
	// SessionKeyCheck identifies the session key itself, which a new over-the-air attachment changes.
	SessionKeyCheck []byte
}
