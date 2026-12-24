package models

// HeardPacketNumber is the first reception of a packet number in an endpoint's present session.
type HeardPacketNumber struct {
	// RxTime is the radio reception time, Unix UTC nanoseconds.
	RxTime int64 `db:"first_rx_time"`
	// Repeat is true when that reception itself repeated an earlier one.
	Repeat bool `db:"is_repeat"`
}
