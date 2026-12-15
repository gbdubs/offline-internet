package places

import (
	"archive/zip"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Hospitals, clinics and pharmacies: community health centers from HRSA,
// which lists every federally funded site with its position (public domain),
// and hospitals, emergency rooms, urgent care, clinics and pharmacies mapped
// in OpenStreetMap (ODbL).

const hrsaSites = "https://data.hrsa.gov/DataDownload/DD_Files/Health_Center_Service_Delivery_and_LookAlike_Sites.csv"

func (d *distiller) health() ([]Point, error) {
	var out []Point
	if pts, err := d.healthCenters(); err == nil {
		out = append(out, pts...)
	} else {
		log.Printf("places: health centers from HRSA: %v", err)
	}
	for i, box := range usRegions {
		els, err := d.overpass(fmt.Sprintf("health-%d", i), `nwr["amenity"~"^(hospital|clinic|pharmacy)$"](`+box+`);nwr["healthcare"~"^(hospital|clinic|urgent_care)$"](`+box+`);`)
		if err != nil {
			log.Printf("places: health from OpenStreetMap, region %d: %v", i, err)
			continue
		}
		for _, e := range els {
			lat, lon := e.Lat, e.Lon
			if e.Center != nil {
				lat, lon = e.Center.Lat, e.Center.Lon
			}
			kind := healthKind(e.Tags)
			if kind == "" || (lat == 0 && lon == 0) {
				continue
			}
			name := strings.TrimSpace(e.Tags["name"])
			if name == "" {
				if kind == "Pharmacy" || kind == "Clinic" {
					continue // an unnamed clinic or pharmacy is rarely one people can find
				}
				name = kind
			}
			out = append(out, Point{Name: storeNumber.ReplaceAllString(name, ""), Lat: lat, Lon: lon, Type: kind})
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no health places from any source")
	}
	return out, nil
}

// healthKind sorts OpenStreetMap's tags. A hospital that says it has an
// emergency department is listed as an emergency room, so "emergency room"
// finds it.
func healthKind(t map[string]string) string {
	switch {
	case t["amenity"] == "hospital" || t["healthcare"] == "hospital":
		if t["emergency"] == "yes" {
			return "Emergency room"
		}
		return "Hospital"
	case t["healthcare"] == "urgent_care" || t["healthcare:speciality"] == "urgent_care" || strings.Contains(strings.ToLower(t["name"]), "urgent care"):
		return "Urgent care"
	case t["amenity"] == "pharmacy":
		return "Pharmacy"
	case t["amenity"] == "clinic" || t["healthcare"] == "clinic":
		return "Clinic"
	}
	return ""
}

// healthCenters reads HRSA's list of health center sites, keeping those at a
// fixed place that anyone can walk into: not mobile vans, school-based sites,
// prisons, or domestic violence shelters, whose addresses are kept private.
func (d *distiller) healthCenters() ([]Point, error) {
	p, err := d.file(hrsaSites, "hrsa-health-centers.csv")
	if err != nil {
		return nil, err
	}
	return readCSV(p, hrsaRow)
}

func hrsaRow(col map[string]int, row []string) (Point, bool) {
	get := func(k string) string {
		if i, ok := col[k]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	switch get("Health Center Service Delivery Site Location Setting Description") {
	case "School", "Correctional Facility", "Transitional Care in Carceral Setting", "Domestic Violence":
		return Point{}, false
	}
	if get("Health Center Location Type Description") == "Mobile Van" || get("Site Status Description") != "Active" {
		return Point{}, false
	}
	lat, e1 := strconv.ParseFloat(get("Geocoding Artifact Address Primary Y Coordinate"), 64)
	lon, e2 := strconv.ParseFloat(get("Geocoding Artifact Address Primary X Coordinate"), 64)
	name := get("Site Name")
	if e1 != nil || e2 != nil || name == "" {
		return Point{}, false
	}
	return Point{Name: titleCase(name), Lat: lat, Lon: lon, Type: "Community health center"}, true
}

// Grocery stores and food markets: every retailer authorized to take SNAP
// benefits, from the USDA (public domain), which covers independent and rural
// grocers that store finders miss, and supermarkets, greengrocers and farm
// shops mapped in OpenStreetMap (ODbL).

const snapRetailers = "https://www.fns.usda.gov/sites/default/files/resource-files/snap-retailer-locator-data2005-2025.zip"

// snapKinds sorts the USDA's store types. Convenience stores are in the
// stores set already, and delivery routes have no shop to go to.
var snapKinds = map[string]string{
	"Super Store": "Grocery", "Supermarket": "Grocery", "Large Grocery Store": "Grocery", "Medium Grocery Store": "Grocery",
	"Small Grocery Store": "Grocery", "Food Buying Co-op": "Grocery", "Military Commissary": "Grocery",
	"Farmers' Market": "Farmers market", "Meat/Poultry Specialty": "Butcher", "Bakery Specialty": "Bakery",
	"Seafood Specialty": "Seafood market", "Fruits/Veg Specialty": "Produce market", "Combination Grocery/Other": "Food store",
}

// snapStoreNumber is a branch number on the end of a name: "SAFEWAY 1234",
// "DOLLAR GENERAL #12", or a state and number: "PAPA MURPHY'S CO091".
var snapStoreNumber = regexp.MustCompile(`(?i)\s*(#\s*\d+|\b(store|str|no\.?|unit)\s*#?\s*\d+|\s\d{3,6}|\s#|\s[A-Z]{2}\s?\d{2,5})\s*$`)

func (d *distiller) grocery() ([]Point, error) {
	var out []Point
	if pts, err := d.snap(); err == nil {
		out = append(out, pts...)
	} else {
		log.Printf("places: grocers from USDA SNAP: %v", err)
	}
	for i, box := range usRegions {
		els, err := d.overpass(fmt.Sprintf("grocery-%d", i), `nwr["shop"~"^(supermarket|greengrocer|farm)$"]["name"](`+box+`);`)
		if err != nil {
			log.Printf("places: grocers from OpenStreetMap, region %d: %v", i, err)
			continue
		}
		for _, e := range els {
			kind := "Grocery"
			if e.Tags["shop"] == "farm" {
				kind = "Farmers market"
			}
			out = append(out, osmPoints([]osmElement{e}, kind)...)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no grocers from any source")
	}
	return out, nil
}

func (d *distiller) snap() ([]Point, error) {
	p, err := d.file(snapRetailers, "snap-retailers.zip")
	if err != nil {
		return nil, err
	}
	zr, err := zip.OpenReader(p)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if !strings.HasSuffix(strings.ToLower(f.Name), ".csv") {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer r.Close()
		return parseCSV(r, snapRow)
	}
	return nil, errors.New("no table in the USDA download")
}

func snapRow(col map[string]int, row []string) (Point, bool) {
	get := func(k string) string {
		if i, ok := col[k]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	kind := snapKinds[get("Store Type")]
	if kind == "" || get("End Date") != "" { // no longer authorized, and likely closed
		return Point{}, false
	}
	lat, e1 := strconv.ParseFloat(get("Latitude"), 64)
	lon, e2 := strconv.ParseFloat(get("Longitude"), 64)
	name := titleCase(strings.TrimSpace(snapStoreNumber.ReplaceAllString(get("Store Name"), "")))
	if e1 != nil || e2 != nil || name == "" {
		return Point{}, false
	}
	return Point{Name: name, Lat: lat, Lon: lon, Type: kind}, true
}

func readCSV(path string, row func(map[string]int, []string) (Point, bool)) ([]Point, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseCSV(f, row)
}

func parseCSV(r io.Reader, row func(map[string]int, []string) (Point, bool)) ([]Point, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	head, err := cr.Read()
	if err != nil {
		return nil, err
	}
	col := map[string]int{}
	for i, h := range head {
		col[strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))] = i
	}
	var out []Point
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue
		}
		if p, ok := row(col, rec); ok {
			out = append(out, p)
		}
	}
	return out, nil
}
