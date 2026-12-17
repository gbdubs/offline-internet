// Package weatherradio refreshes Ark's bundled NOAA Weather Radio directory.
package weatherradio

import _ "embed"

//go:embed directory.json
var Snapshot []byte

type directory struct {
	Retrieved   string             `json:"retrieved"`
	SourceDate  string             `json:"sourceDate"`
	States      map[string]string  `json:"states"`
	Stations    map[string]station `json:"stations"`
	Areas       []area             `json:"areas"`
	sameMatches int
}

type station struct {
	Name      string      `json:"name"`
	State     string      `json:"state"`
	Frequency string      `json:"frequency"`
	Point     *[2]float64 `json:"point,omitempty"` // latitude, longitude
}

type area struct {
	Code       string    `json:"code"`
	Name       string    `json:"name"`
	Alias      string    `json:"alias,omitempty"`
	State      string    `json:"state"`
	NoCoverage bool      `json:"noCoverage,omitempty"`
	Listings   []listing `json:"listings,omitempty"`
}

type listing struct {
	Callsign string `json:"callsign"`
	Partial  string `json:"partial,omitempty"`
	Note     string `json:"note,omitempty"`
}
