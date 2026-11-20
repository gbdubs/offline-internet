package planner

import (
	"encoding/json"
	"strings"
	"testing"
)

func plan(t *testing.T, in Input) *Plan {
	t.Helper()
	d, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if in.Climate == "" {
		in.Climate, in.LastFrost, in.FirstFrost = "frost", "04-20", "10-20"
	}
	if in.Space == "" {
		in.Space, in.Water, in.Sun, in.Seeds, in.Goal, in.Indoors = "plot", "plenty", "full", "any", "quick", true
	}
	p, err := Make(d, in)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func names(s []Suggestion) map[string]bool {
	m := map[string]bool{}
	for _, x := range s {
		m[x.Crop] = true
	}
	return m
}

func TestSeasonsInATemperateClimate(t *testing.T) {
	spring := plan(t, Input{Today: "2027-03-25"})
	now, start := names(spring.Now), names(spring.Start)
	if !now["peas"] || !now["spinach"] || now["bush-beans"] || now["tomato"] {
		t.Errorf("early spring: %v", now)
	}
	if !start["tomato"] {
		t.Errorf("tomatoes should be started indoors: %v", start)
	}
	if !names(spring.Soon)["bush-beans"] {
		t.Errorf("beans should be coming up: %v", spring.Soon)
	}
	summer := names(plan(t, Input{Today: "2027-06-10"}).Now)
	if !summer["bush-beans"] || !summer["corn"] || summer["peas"] {
		t.Errorf("early summer: %v", summer)
	}
	fall := names(plan(t, Input{Today: "2027-08-25"}).Now)
	if !fall["spinach"] || !fall["kale"] || fall["corn"] || fall["tomato"] {
		t.Errorf("late summer: %v", fall)
	}
	winter := plan(t, Input{Today: "2027-12-20"})
	if len(winter.Now) != 0 || winter.Phase != "Winter: plan and prepare" {
		t.Errorf("winter: %s %v", winter.Phase, names(winter.Now))
	}
	if !names(plan(t, Input{Today: "2027-10-15"}).Now)["garlic"] {
		t.Error("garlic belongs around first frost")
	}
}

func TestSouthernHemisphereSeasonCrossesNewYear(t *testing.T) {
	in := Input{Today: "2027-11-20", Climate: "frost", LastFrost: "10-01", FirstFrost: "04-20"}
	now := names(plan(t, in).Now)
	if !now["corn"] || !now["bush-beans"] {
		t.Errorf("southern summer: %v", now)
	}
	in.Today = "2027-07-01"
	if p := plan(t, in); names(p.Now)["corn"] {
		t.Errorf("corn in southern winter: %v", names(p.Now))
	}
}

func TestShortSeasonRulesOutLongCrops(t *testing.T) {
	now := names(plan(t, Input{Today: "2027-06-15", Climate: "frost", LastFrost: "06-01", FirstFrost: "08-30"}).Now)
	if now["peanut"] || now["winter-squash"] {
		t.Errorf("won't mature in time: %v", now)
	}
	if !now["bush-beans"] {
		t.Errorf("quick crop should fit: %v", now)
	}
}

func TestProtectionExtendsTheSeason(t *testing.T) {
	base := Input{Today: "2027-03-01"}
	if names(plan(t, base).Now)["lettuce"] {
		t.Fatal("too early without protection")
	}
	base.Protection = "frame"
	if !names(plan(t, base).Now)["lettuce"] {
		t.Error("a cold frame should allow lettuce")
	}
}

func TestResourcesFilterAndRank(t *testing.T) {
	in := Input{Today: "2027-06-01", Space: "containers", Water: "plenty", Sun: "full", Seeds: "any", Goal: "quick", Indoors: true}
	if n := names(plan(t, in).Now); n["corn"] || n["winter-squash"] || !n["bush-beans"] {
		t.Errorf("containers: %v", n)
	}
	in = Input{Today: "2027-06-01", Space: "plot", Water: "plenty", Sun: "part", Seeds: "any", Goal: "quick", Indoors: true}
	if n := names(plan(t, in).Now); n["corn"] || n["tomato"] {
		t.Errorf("part sun: %v", n)
	}
	in = Input{Today: "2027-06-01", Space: "plot", Water: "plenty", Sun: "full", Seeds: "grocery", Goal: "calories", Indoors: false}
	p := plan(t, in)
	if len(p.Now) == 0 || p.Now[0].Grocery == "" || names(p.Now)["summer-squash"] {
		t.Errorf("grocery seed: %+v", p.Now)
	}
	if first := p.Now[0].Crop; first != "corn" && first != "sweet-potato" && first != "peanut" {
		t.Errorf("calorie goal led with %s", first)
	}
	in = Input{Today: "2027-06-01", Space: "plot", Water: "plenty", Sun: "full", Seeds: "have", Have: []string{"corn"}, Goal: "quick", Indoors: true}
	if n := names(plan(t, in).Now); len(n) != 1 || !n["corn"] {
		t.Errorf("have: %v", n)
	}
}

func TestFrostFreeAndRainfed(t *testing.T) {
	base := Input{Climate: "frost-free", Space: "plot", Water: "plenty", Sun: "full", Seeds: "any", Goal: "quick", Indoors: true}
	base.Today = "2027-01-10"
	if n := names(plan(t, base).Now); !n["lettuce"] || n["corn"] || n["garlic"] {
		t.Errorf("mild season: %v", n)
	}
	base.Today = "2027-08-01"
	if n := names(plan(t, base).Now); !n["cowpeas"] || n["lettuce"] {
		t.Errorf("hot season: %v", n)
	}
	base.South, base.Today = true, "2027-07-10"
	if !names(plan(t, base).Now)["lettuce"] {
		t.Error("southern mild season is mid-year")
	}
	rain := Input{Climate: "frost-free", Space: "plot", Water: "rain", Sun: "full", Seeds: "any", Goal: "calories", Indoors: true, RainStart: 6, RainMonths: 3, Today: "2027-06-10"}
	if n := names(plan(t, rain).Now); !n["cowpeas"] || n["peanut"] {
		t.Errorf("rainfed: %v", n)
	}
	rain.Today = "2027-10-01"
	if names(plan(t, rain).Now)["cowpeas"] {
		t.Error("rains have passed")
	}
}

func TestSweetPotatoesUseSlips(t *testing.T) {
	for _, s := range plan(t, Input{Today: "2027-04-05"}).Soon {
		if s.Crop == "sweet-potato" && s.How != "Sprout slips indoors" {
			t.Errorf("how = %q", s.How)
		}
	}
}

func TestEmptyResultsAreEmptyLists(t *testing.T) {
	p := plan(t, Input{Today: "2027-12-20", Space: "containers", Water: "plenty", Sun: "full", Seeds: "have", Goal: "quick"})
	b, _ := json.Marshal(p)
	if strings.Contains(string(b), "null") {
		t.Errorf("the interface can't read null lists: %s", b)
	}
}

func TestEveryDateProducesAPlan(t *testing.T) {
	p := plan(t, Input{Today: "2028-02-29"})
	if len(p.Months) != 12 || p.Phase == "" || len(p.Tasks) == 0 {
		t.Errorf("%+v", p)
	}
}
