package bssciservices

import "github.com/Kiloiot/kilo-service-center/KC-Core/internal/testsupport/stationtest"

// everyStation is a station view under which every station is the tenant's own.
func everyStation() StationSight {
	return stationtest.Directory(stationtest.Everyone{})
}
