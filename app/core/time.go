package core

import "time"

var displayLocation = loadDisplayLocation()

func loadDisplayLocation() *time.Location {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err == nil {
		return location
	}
	return time.FixedZone("Asia/Shanghai", 8*60*60)
}

func DisplayLocation() *time.Location {
	return displayLocation
}

func DisplayNow() time.Time {
	return time.Now().In(displayLocation)
}
