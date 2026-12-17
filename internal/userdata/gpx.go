package userdata

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

// WriteGPX writes features in GPX, the format GPS devices and other map apps
// read. GPX has no areas, so an area is a track that comes back to its start,
// marked as an area.
func WriteGPX(w io.Writer, features []Feature) error {
	esc := html.EscapeString
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<gpx version="1.1" creator="Ark" xmlns="http://www.topografix.com/GPX/1/1">` + "\n")
	for _, f := range features {
		if (f.Kind == "point" || f.Kind == "closed") && len(f.Points) == 1 {
			fmt.Fprintf(&b, ` <wpt lat="%.7f" lon="%.7f"><name>%s</name>`, f.Points[0][0], f.Points[0][1], esc(f.Title))
			desc := f.Note
			if f.Kind == "closed" { // other apps don't know closures, so say what it is
				desc = strings.TrimSpace(fmt.Sprintf("Closed within %.0f m. %s", f.Meters, f.Note))
			}
			if desc != "" {
				fmt.Fprintf(&b, `<desc>%s</desc>`, esc(desc))
			}
			if f.Kind == "closed" {
				b.WriteString("<type>Closed</type>")
			} else if f.Icon != "" && f.Icon != "pin" {
				fmt.Fprintf(&b, "<sym>%s</sym>", esc(f.Icon))
			}
			b.WriteString("</wpt>\n")
		}
	}
	for _, f := range features {
		if f.Kind != "line" && f.Kind != "track" && f.Kind != "area" {
			continue
		}
		fmt.Fprintf(&b, " <trk><name>%s</name>", esc(f.Title))
		if f.Note != "" {
			fmt.Fprintf(&b, `<desc>%s</desc>`, esc(f.Note))
		}
		if f.Kind != "track" {
			fmt.Fprintf(&b, "<type>%s</type>", map[string]string{"line": "Line", "area": "Area"}[f.Kind])
		}
		b.WriteString("<trkseg>\n")
		pts := f.Points
		if f.Kind == "area" && len(pts) > 0 {
			pts = append(pts, pts[0])
		}
		for _, p := range pts {
			fmt.Fprintf(&b, `  <trkpt lat="%.7f" lon="%.7f"/>`+"\n", p[0], p[1])
		}
		b.WriteString(" </trkseg></trk>\n")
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
	Sym  string  `xml:"sym"`
	Type string  `xml:"type"`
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
		Type     string `xml:"type"`
		Segments []struct {
			Points []gpxPoint `xml:"trkpt"`
		} `xml:"trkseg"`
	} `xml:"trk"`
}

func lengthOf(pts [][2]float64) float64 {
	m := 0.0
	for i := 1; i < len(pts); i++ {
		m += haversine(pts[i-1][0], pts[i-1][1], pts[i][0], pts[i][1])
	}
	return math.Round(m)
}

// ReadGPX reads waypoints, routes and tracks from a GPX file.
func ReadGPX(r io.Reader) ([]Feature, error) {
	var f gpxFile
	if err := xml.NewDecoder(io.LimitReader(r, 64<<20)).Decode(&f); err != nil {
		return nil, errors.New("that file isn't a GPX file Ark can read")
	}
	now := time.Now()
	var out []Feature
	path := func(name, desc, typ string, pts []gpxPoint, n int) {
		if len(pts) < 2 {
			return
		}
		ft := Feature{Kind: "track", Title: strings.TrimSpace(name), Note: strings.TrimSpace(desc), At: now}
		switch strings.ToLower(strings.TrimSpace(typ)) {
		case "area":
			ft.Kind, ft.Fill = "area", 25
		case "line":
			ft.Kind = "line"
		}
		if ft.Title == "" {
			ft.Title = fmt.Sprintf("Imported %s %d", ft.Kind, n)
		}
		for _, p := range pts {
			ft.Points = append(ft.Points, [2]float64{p.Lat, p.Lon})
		}
		if ft.Kind == "area" && len(ft.Points) > 3 && ft.Points[0] == ft.Points[len(ft.Points)-1] {
			ft.Points = ft.Points[:len(ft.Points)-1]
		}
		if ft.Kind == "area" && len(ft.Points) < 3 {
			ft.Kind, ft.Fill = "line", 0
		}
		if ft.Kind != "area" {
			ft.Meters = lengthOf(ft.Points)
		}
		out = append(out, ft)
	}
	for _, w := range f.Waypoints {
		t := strings.TrimSpace(w.Name)
		if t == "" {
			t = "Waypoint"
		}
		ft := Feature{Kind: "point", Title: t, Note: strings.TrimSpace(w.Desc), Icon: strings.ToLower(strings.TrimSpace(w.Sym)), Points: [][2]float64{{w.Lat, w.Lon}}, At: now}
		if strings.EqualFold(strings.TrimSpace(w.Type), "closed") {
			ft.Kind, ft.Icon, ft.Meters = "closed", "", parseClosedMeters(ft.Note)
		}
		out = append(out, ft)
	}
	for i, rt := range f.Routes {
		path(rt.Name, rt.Desc, "", rt.Points, i+1)
	}
	for i, t := range f.Tracks {
		var pts []gpxPoint
		for _, s := range t.Segments {
			pts = append(pts, s.Points...)
		}
		path(t.Name, t.Desc, t.Type, pts, i+1)
	}
	if len(out) == 0 {
		return nil, errors.New("that GPX file has no waypoints, routes or tracks")
	}
	return out, nil
}

// parseClosedMeters reads back "Closed within 40 m." as Ark writes it.
func parseClosedMeters(desc string) float64 {
	var m float64
	if _, err := fmt.Sscanf(desc, "Closed within %f m.", &m); err == nil {
		return m
	}
	return 30
}

func haversine(a, b, c, d float64) float64 {
	const r = math.Pi / 180
	x := math.Pow(math.Sin((c-a)*r/2), 2) + math.Cos(a*r)*math.Cos(c*r)*math.Pow(math.Sin((d-b)*r/2), 2)
	return 12742000 * math.Asin(math.Min(1, math.Sqrt(x)))
}

// --- GeoJSON ---

type geoFeature struct {
	Type       string         `json:"type"`
	Properties map[string]any `json:"properties"`
	Geometry   *geoGeometry   `json:"geometry"`
}

type geoGeometry struct {
	Type        string          `json:"type"`
	Coordinates json.RawMessage `json:"coordinates"`
	Geometries  []geoGeometry   `json:"geometries,omitempty"`
}

// lonLat turns Ark's latitude, longitude pairs into GeoJSON's longitude, latitude.
func lonLat(pts [][2]float64) [][2]float64 {
	out := make([][2]float64, len(pts))
	for i, p := range pts {
		out[i] = [2]float64{p[1], p[0]}
	}
	return out
}

// WriteGeoJSON writes features as a GeoJSON FeatureCollection. Properties use
// the names other map apps understand (simplestyle), and Ark's own besides,
// so the file comes back into Ark as it was.
func WriteGeoJSON(w io.Writer, features []Feature) error {
	return writeGeoJSON(w, features, nil)
}

func mapBytes(m Map) ([]byte, error) {
	var buf bytes.Buffer
	err := writeGeoJSON(&buf, m.Features, &m.MapInfo)
	return buf.Bytes(), err
}

func writeGeoJSON(w io.Writer, features []Feature, info *MapInfo) error {
	type out struct {
		Type       string         `json:"type"`
		Properties map[string]any `json:"properties"`
		Geometry   map[string]any `json:"geometry"`
	}
	list := []out{}
	for _, f := range features {
		p := map[string]any{}
		maps.Copy(p, f.Properties)
		p["name"], p["ark:kind"] = f.Title, f.Kind
		if f.Note != "" {
			p["description"] = f.Note
		}
		if f.Color != "" {
			p["stroke"], p["marker-color"] = f.Color, f.Color
			if f.Kind == "area" {
				p["fill"] = f.Color
			}
		}
		if f.Icon != "" {
			p["ark:icon"] = f.Icon
		}
		if f.Width > 0 {
			p["stroke-width"] = f.Width
		}
		if f.Dash != "" {
			p["ark:dash"] = f.Dash
		}
		if f.Kind == "area" {
			p["fill-opacity"] = float64(f.Fill) / 100
		}
		if f.Mode != "" {
			p["ark:mode"] = f.Mode
		}
		if f.Meters > 0 {
			p["ark:meters"] = f.Meters
		}
		if info != nil {
			if len(f.Points) == 0 {
				return errors.New("missing map coordinates")
			}
			p["ark:id"], p["ark:at"], p["ark:hidden"] = f.ID, f.At, f.Hidden
			if len(f.Waypoints) > 0 {
				p["ark:waypoints"] = lonLat(f.Waypoints)
			}
		}
		var g map[string]any
		switch f.Kind {
		case "point", "closed":
			g = map[string]any{"type": "Point", "coordinates": lonLat(f.Points)[0]}
		case "line", "track":
			g = map[string]any{"type": "LineString", "coordinates": lonLat(f.Points)}
		case "area":
			ring := lonLat(append(f.Points[:len(f.Points):len(f.Points)], f.Points[0]))
			g = map[string]any{"type": "Polygon", "coordinates": [][][2]float64{ring}}
		}
		list = append(list, out{Type: "Feature", Properties: p, Geometry: g})
	}
	e := json.NewEncoder(w)
	doc := map[string]any{"type": "FeatureCollection", "features": list}
	if info != nil {
		doc["ark:note"], doc["ark:created"] = info.Note, info.Created
	}
	return e.Encode(doc)
}

// ReadGeoJSON reads points, lines and areas from GeoJSON. Areas keep their
// outer edge only.
func ReadGeoJSON(r io.Reader) ([]Feature, error) {
	return readGeoJSON(r, nil)
}

func readGeoJSON(r io.Reader, info *MapInfo) ([]Feature, error) {
	var doc struct {
		Note        string          `json:"ark:note"`
		Created     time.Time       `json:"ark:created"`
		Type        string          `json:"type"`
		Features    []geoFeature    `json:"features"`
		Properties  map[string]any  `json:"properties"`
		Geometry    *geoGeometry    `json:"geometry"`
		Coordinates json.RawMessage `json:"coordinates"`
		Geometries  []geoGeometry   `json:"geometries"`
	}
	if err := json.NewDecoder(io.LimitReader(r, 64<<20)).Decode(&doc); err != nil {
		return nil, errors.New("that file isn't GeoJSON Ark can read")
	}
	if info != nil {
		if doc.Type != "FeatureCollection" || doc.Features == nil {
			return nil, errors.New("expected a GeoJSON feature collection")
		}
		info.Note, info.Created = doc.Note, doc.Created
	}
	list := doc.Features
	switch doc.Type {
	case "FeatureCollection":
	case "Feature":
		list = []geoFeature{{Type: "Feature", Properties: doc.Properties, Geometry: doc.Geometry}}
	default: // a geometry by itself
		list = []geoFeature{{Type: "Feature", Geometry: &geoGeometry{Type: doc.Type, Coordinates: doc.Coordinates, Geometries: doc.Geometries}}}
	}
	now := time.Now()
	var out []Feature
	for n, gf := range list {
		if info != nil && (gf.Geometry == nil || !slices.Contains([]string{"Point", "LineString", "Polygon"}, gf.Geometry.Type)) {
			return nil, errors.New("unsupported map geometry")
		}
		if gf.Geometry == nil {
			continue
		}
		str := func(k string) string { s, _ := gf.Properties[k].(string); return strings.TrimSpace(s) }
		num := func(k string) float64 { v, _ := gf.Properties[k].(float64); return v }
		base := Feature{Title: str("name"), Note: str("description"), At: now}
		if info != nil {
			base.ID = str("ark:id")
			base.Hidden, _ = gf.Properties["ark:hidden"].(bool)
			if at, err := time.Parse(time.RFC3339Nano, str("ark:at")); err == nil {
				base.At = at
			}
			if w := gf.Properties["ark:waypoints"]; w != nil {
				raw, _ := json.Marshal(w)
				var pts [][2]float64
				if err := json.Unmarshal(raw, &pts); err != nil {
					return nil, err
				}
				base.Waypoints = lonLat(pts)
			}
		}
		if base.Title == "" && info == nil {
			base.Title = str("title")
		}
		base.Color = str("stroke")
		if base.Color == "" {
			base.Color = str("marker-color")
		}
		base.Icon, base.Dash, base.Mode, base.Width, base.Meters = str("ark:icon"), str("ark:dash"), str("ark:mode"), num("stroke-width"), num("ark:meters")
		kind := str("ark:kind")
		fill, hasFill := gf.Properties["fill-opacity"].(float64)
		for _, key := range []string{"name", "description", "ark:kind", "ark:icon", "ark:dash", "ark:mode", "ark:meters", "ark:id", "ark:at", "ark:hidden", "ark:waypoints", "stroke", "marker-color", "stroke-width", "fill", "fill-opacity"} {
			delete(gf.Properties, key)
		}
		if len(gf.Properties) > 0 {
			base.Properties = gf.Properties
		}
		add := func(kindFor string, pts [][2]float64) {
			f := base
			f.Kind = kindFor
			if kind == "track" && kindFor == "line" || kind == "closed" && kindFor == "point" {
				f.Kind = kind
			}
			f.Points = pts
			if f.Kind == "area" {
				f.Fill = 25
				if hasFill {
					f.Fill = int(math.Round(fill * 100))
				}
				if len(pts) > 3 && pts[0] == pts[len(pts)-1] {
					f.Points = pts[:len(pts)-1]
				}
			}
			if info == nil && (f.Kind == "line" || f.Kind == "track") && f.Meters == 0 {
				f.Meters = lengthOf(f.Points)
			}
			if info == nil && f.Title == "" && f.Kind != "closed" {
				f.Title = fmt.Sprintf("Imported %s %d", f.Kind, n+1)
			}
			out = append(out, f)
		}
		var walk func(g geoGeometry)
		walk = func(g geoGeometry) {
			var one [2]float64
			var many [][2]float64
			var rings [][][2]float64
			var polys [][][][2]float64
			flip := func(pts [][2]float64) [][2]float64 {
				o := make([][2]float64, len(pts))
				for i, p := range pts {
					o[i] = [2]float64{p[1], p[0]}
				}
				return o
			}
			switch g.Type {
			case "Point":
				if json.Unmarshal(g.Coordinates, &one) == nil {
					add("point", [][2]float64{{one[1], one[0]}})
				}
			case "MultiPoint":
				if json.Unmarshal(g.Coordinates, &many) == nil {
					for _, p := range many {
						add("point", [][2]float64{{p[1], p[0]}})
					}
				}
			case "LineString":
				if json.Unmarshal(g.Coordinates, &many) == nil && len(many) >= 2 {
					add("line", flip(many))
				}
			case "MultiLineString":
				if json.Unmarshal(g.Coordinates, &rings) == nil {
					for _, l := range rings {
						if len(l) >= 2 {
							add("line", flip(l))
						}
					}
				}
			case "Polygon":
				if json.Unmarshal(g.Coordinates, &rings) == nil && len(rings) > 0 && (info == nil || len(rings) == 1) && len(rings[0]) >= 4 {
					add("area", flip(rings[0]))
				}
			case "MultiPolygon":
				if json.Unmarshal(g.Coordinates, &polys) == nil {
					for _, p := range polys {
						if len(p) > 0 && len(p[0]) >= 4 {
							add("area", flip(p[0]))
						}
					}
				}
			case "GeometryCollection":
				for _, x := range g.Geometries {
					walk(x)
				}
			}
		}
		walk(*gf.Geometry)
		if info != nil && len(out) != n+1 {
			return nil, errors.New("invalid geometry in map file")
		}
	}
	if info != nil && len(out) == 0 {
		return []Feature{}, nil
	}
	if len(out) == 0 {
		return nil, errors.New("that GeoJSON file has no points, lines or areas")
	}
	return out, nil
}
