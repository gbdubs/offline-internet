package places

import (
	"strings"
	"testing"
)

func TestHealthKinds(t *testing.T) {
	for _, c := range []struct {
		tags map[string]string
		want string
	}{
		{map[string]string{"amenity": "hospital", "emergency": "yes"}, "Emergency room"},
		{map[string]string{"amenity": "hospital"}, "Hospital"},
		{map[string]string{"healthcare": "clinic", "name": "Peak Urgent Care"}, "Urgent care"},
		{map[string]string{"amenity": "clinic"}, "Clinic"},
		{map[string]string{"amenity": "pharmacy"}, "Pharmacy"},
		{map[string]string{"amenity": "dentist"}, ""},
	} {
		if got := healthKind(c.tags); got != c.want {
			t.Errorf("%v: %q, want %q", c.tags, got, c.want)
		}
	}
}

func TestReadingTheFederalLists(t *testing.T) {
	// HRSA: fixed sites only, nothing whose address is kept private.
	hrsa := "Site Name,Site Status Description,Health Center Location Type Description,Health Center Service Delivery Site Location Setting Description,Geocoding Artifact Address Primary X Coordinate,Geocoding Artifact Address Primary Y Coordinate\n" +
		"CLINICA FAMILIAR,Active,Permanent,All Other Clinic Types,-105.1,39.7\n" +
		"School Clinic,Active,Permanent,School,-105.2,39.8\n" +
		"Van 2,Active,Mobile Van,All Other Clinic Types,-105.3,39.9\n" +
		"Safe House,Active,Permanent,Domestic Violence,-105.4,39.9\n"
	d := &distiller{}
	_ = d
	pts, err := parseCSV(strings.NewReader("\ufeff"+hrsa), func(col map[string]int, row []string) (Point, bool) {
		return hrsaRow(col, row)
	})
	if err != nil || len(pts) != 1 || pts[0].Name != "Clinica Familiar" || pts[0].Type != "Community health center" || pts[0].Lat != 39.7 {
		t.Fatalf("%v %+v", err, pts)
	}
	// SNAP: still authorized, grocers rather than gas stations, names tidied.
	snap := "Store Name,Store Type,Latitude,Longitude,End Date\n" +
		"SAFEWAY 1234,Supermarket,39.7,-105.0,\n" +
		"KING SOOPERS #15,Super Store,39.8,-105.1,\n" +
		"QUICK STOP,Convenience Store,39.9,-105.2,\n" +
		"OLD MARKET,Small Grocery Store,40.0,-105.3,3/1/2016\n" +
		"BOULDER COUNTY FARMERS MARKET,Farmers' Market,40.01,-105.27,\n" +
		"PAPA MURPHY'S TAKE AND BAKE PIZZA CO091,Bakery Specialty,40.02,-105.2,\n"
	pts, err = parseCSV(strings.NewReader(snap), snapRow)
	if err != nil || len(pts) != 4 || pts[3].Name != "Papa Murphy's Take and Bake Pizza" || pts[3].Type != "Bakery" {
		t.Fatalf("%v %+v", err, pts)
	}
	if pts[0].Name != "Safeway" || pts[1].Name != "King Soopers" || pts[2].Type != "Farmers market" || pts[2].Name != "Boulder County Farmers Market" {
		t.Fatalf("%+v", pts)
	}
}
