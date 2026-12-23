package models

// BaseStationStatistics represents aggregated statistics for Base Stations
type BaseStationStatistics struct {
	TotalCount   int64 `db:"total_count" json:"total_count"`
	OnlineCount  int64 `db:"online_count" json:"online_count"`
	OfflineCount int64 `db:"offline_count" json:"offline_count"`
	BSSCICount   int64 `db:"bssci_count" json:"bssci_count"`
	MQTTCount    int64 `db:"mqtt_count" json:"mqtt_count"`
}

// SessionStatistics represents aggregated session statistics
type SessionStatistics struct {
	TotalSessions          int64   `json:"total_sessions"`
	ActiveSessions         int64   `json:"active_sessions"`
	TerminatedSessions     int64   `json:"terminated_sessions"`
	ResumableSessions      int64   `json:"resumable_sessions"`
	AverageSessionDuration float64 `json:"average_session_duration_hours"`
	TotalSessionTime       float64 `json:"total_session_time_hours"`
}
