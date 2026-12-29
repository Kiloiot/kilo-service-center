package models

// ReadingFacts is what a reading offers a command: the number it was received under and when the endpoint's window follows it.
type ReadingFacts struct {
	SetupNumber   int64  `db:"setup_number"`
	SessionNumber int64  `db:"session_number"`
	PacketCnt     int64  `db:"packet_cnt"`
	RxTime        int64  `db:"rx_time"`
	Mode          string `db:"mode"`
}
