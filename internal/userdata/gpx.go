package userdata

import (
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"strings"
	"time"
)

// WriteGPX writes items in GPX, the format GPS devices and other map apps read.
func WriteGPX(w io.Writer, items []MapItem) error {
	esc := html.EscapeString
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<gpx version="1.1" creator="Ark" xmlns="http://www.topografix.com/GPX/1/1">` + "\n")
	for _, it := range items {
		if (it.Kind == "marker" || it.Kind == "closed") && len(it.Points) == 1 {
			fmt.Fprintf(&b, ` <wpt lat="%.7f" lon="%.7f"><name>%s</name>`, it.Points[0][0], it.Points[0][1], esc(it.Title))
			desc := it.Note
			if it.Kind == "closed" { // other apps don't know closures, so say what it is
				desc = strings.TrimSpace(fmt.Sprintf("Closed within %.0f m. %s", it.Meters, it.Note))
			}
			if desc != "" {
				fmt.Fprintf(&b, `<desc>%s</desc>`, esc(desc))
			}
			if it.Kind == "closed" {
				b.WriteString("<type>Closed</type>")
			}
			b.WriteString("</wpt>\n")
		}
	}
	for _, it := range items {
		if it.Kind == "path" {
			fmt.Fprintf(&b, " <trk><name>%s</name>", esc(it.Title))
			if it.Note != "" {
				fmt.Fprintf(&b, `<desc>%s</desc>`, esc(it.Note))
			}
			b.WriteString("<trkseg>\n")
			for _, p := range it.Points {
				fmt.Fprintf(&b, `  <trkpt lat="%.7f" lon="%.7f"/>`+"\n", p[0], p[1])
			}
			b.WriteString(" </trkseg></trk>\n")
		}
	}
	b.WriteString("</gpx>\n")
	_, err := io.WriteString(w, b.String())
	return err
}

type gpxPoint struct {
	Lat  float64 `xml:"lat,attr"`
	Lon  float64 `xml:"lon,attr"`
	Name string  `xml:"name"`
	Desc string  `xml:"desc"`
}

type gpxFile struct {
	Waypoints []gpxPoint `xml:"wpt"`
	Routes    []struct {
		Name   string     `xml:"name"`
		Desc   string     `xml:"desc"`
		Points []gpxPoint `xml:"rtept"`
	} `xml:"rte"`
	Tracks []struct {
		Name     string `xml:"name"`
		Desc     string `xml:"desc"`
		Segments []struct {
			Points []gpxPoint `xml:"trkpt"`
		} `xml:"trkseg"`
	} `xml:"trk"`
}

// ReadGPX reads waypoints, routes and tracks from a GPX file.
func ReadGPX(r io.Reader) ([]MapItem, error) {
	var f gpxFile
	if err := xml.NewDecoder(io.LimitReader(r, 64<<20)).Decode(&f); err != nil {
		return nil, errors.New("that file isn't a GPX file Ark can read")
	}
	now := time.Now()
	var out []MapItem
	path := func(name, desc string, pts []gpxPoint, n int) {
		if len(pts) < 2 {
			return
		}
		it := MapItem{Kind: "path", Title: strings.TrimSpace(name), Note: strings.TrimSpace(desc), At: now}
		if it.Title == "" {
			it.Title = fmt.Sprintf("Imported path %d", n)
		}
		for i, p := range pts {
			it.Points = append(it.Points, [2]float64{p.Lat, p.Lon})
			if i > 0 {
				a, b := pts[i-1], p
				it.Meters += haversine(a.Lat, a.Lon, b.Lat, b.Lon)
			}
		}
		it.Meters = math.Round(it.Meters)
		out = append(out, it)
	}
	for _, w := range f.Waypoints {
		t := strings.TrimSpace(w.Name)
		if t == "" {
			t = "Waypoint"
		}
		out = append(out, MapItem{Kind: "marker", Title: t, Note: strings.TrimSpace(w.Desc), Points: [][2]float64{{w.Lat, w.Lon}}, At: now})
	}
	for i, rt := range f.Routes {
		path(rt.Name, rt.Desc, rt.Points, i+1)
	}
	for i, t := range f.Tracks {
		var pts []gpxPoint
		for _, s := range t.Segments {
			pts = append(pts, s.Points...)
		}
		path(t.Name, t.Desc, pts, i+1)
	}
	if len(out) == 0 {
		return nil, errors.New("that GPX file has no waypoints, routes or tracks")
	}
	return out, nil
}

func haversine(a, b, c, d float64) float64 {
	const r = math.Pi / 180
	x := math.Pow(math.Sin((c-a)*r/2), 2) + math.Cos(a*r)*math.Cos(c*r)*math.Pow(math.Sin((d-b)*r/2), 2)
	return 12742000 * math.Asin(math.Min(1, math.Sqrt(x)))
}
