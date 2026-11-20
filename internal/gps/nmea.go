// Package gps reads position from a USB GPS receiver. Nearly all of them,
// including inexpensive u-blox "G-Mouse" models, appear on a Mac as a serial
// device and send plain-text NMEA sentences, so no driver is needed.
package gps

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// Fix is the receiver's latest position.
type Fix struct {
	Lat      float64   `json:"lat"`
	Lon      float64   `json:"lon"`
	Alt      float64   `json:"alt"`      // meters above sea level
	Speed    float64   `json:"speed"`    // km/h
	Course   float64   `json:"course"`   // degrees from north
	Accuracy float64   `json:"accuracy"` // rough radius in meters
	Sats     int       `json:"sats"`     // used in the fix
	InView   int       `json:"inView"`
	Quality  int       `json:"quality"` // 0 none, 1 GPS, 2 differential
	Time     time.Time `json:"time"`    // from the satellites
	Got      time.Time `json:"got"`     // when Ark received it
}

// validSentence checks an NMEA line's checksum and returns its fields.
func validSentence(line string) ([]string, bool) {
	line = strings.TrimSpace(line)
	if len(line) < 7 || line[0] != '$' {
		return nil, false
	}
	body, sum, ok := strings.Cut(line[1:], "*")
	if !ok || len(sum) < 2 {
		return nil, false
	}
	want, err := strconv.ParseUint(sum[:2], 16, 8)
	if err != nil {
		return nil, false
	}
	var x byte
	for i := 0; i < len(body); i++ {
		x ^= body[i]
	}
	if x != byte(want) {
		return nil, false
	}
	f := strings.Split(body, ",")
	if len(f[0]) != 5 {
		return nil, false
	}
	return f, true
}

func coord(v, hemi string, degDigits int) (float64, bool) {
	if len(v) < degDigits+2 {
		return 0, false
	}
	d, e1 := strconv.Atoi(v[:degDigits])
	m, e2 := strconv.ParseFloat(v[degDigits:], 64)
	if e1 != nil || e2 != nil || m >= 60 {
		return 0, false
	}
	x := float64(d) + m/60
	if hemi == "S" || hemi == "W" {
		x = -x
	}
	return x, true
}

func num(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

// apply updates a fix from one sentence, reporting whether the position changed.
func (f *Fix) apply(fields []string, now time.Time) bool {
	switch fields[0][2:] {
	case "GGA": // time, lat, N, lon, W, quality, satellites, HDOP, altitude
		if len(fields) < 10 {
			return false
		}
		q, _ := strconv.Atoi(fields[6])
		f.Quality = q
		if q == 0 {
			return false
		}
		lat, ok1 := coord(fields[2], fields[3], 2)
		lon, ok2 := coord(fields[4], fields[5], 3)
		if !ok1 || !ok2 {
			return false
		}
		f.Lat, f.Lon, f.Got = lat, lon, now
		f.Sats, _ = strconv.Atoi(fields[7])
		if h := num(fields[8]); h > 0 {
			f.Accuracy = math.Round(h * 5) // HDOP times a typical receiver error
		}
		f.Alt = num(fields[9])
		return true
	case "RMC": // time, status, lat, N, lon, W, knots, course, date
		if len(fields) < 10 || fields[2] != "A" {
			return false
		}
		lat, ok1 := coord(fields[3], fields[4], 2)
		lon, ok2 := coord(fields[5], fields[6], 3)
		if !ok1 || !ok2 {
			return false
		}
		f.Lat, f.Lon, f.Got = lat, lon, now
		f.Speed = math.Round(num(fields[7])*1.852*10) / 10
		f.Course = num(fields[8])
		if t, err := time.Parse("020106 150405", fields[9]+" "+strings.Split(fields[1], ".")[0]); err == nil {
			f.Time = t
		}
		if f.Quality == 0 {
			f.Quality = 1
		}
		return true
	case "GSV":
		if len(fields) > 3 {
			f.InView, _ = strconv.Atoi(fields[3])
		}
	}
	return false
}
