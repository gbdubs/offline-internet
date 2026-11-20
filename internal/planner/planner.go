// Package planner suggests what to grow now, given a place, a date and the
// resources at hand. All data ships with Ark, so it works offline.
package planner

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
)

type Crop struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Cool       bool   `json:"cool"`
	Direct     []int  `json:"direct"`     // sowing window, weeks relative to last frost
	Transplant []int  `json:"transplant"` // setting-out window, same scale
	Lead       int    `json:"lead"`       // weeks from indoor sowing to transplant
	Days       int    `json:"days"`       // from sowing, or from transplanting
	Tol        int    `json:"tol"`        // weeks it keeps yielding after first frost
	Fall       bool   `json:"fall"`
	Succession bool   `json:"succession"`
	Garlic     bool   `json:"garlic"`
	Heat       bool   `json:"heat"`
	Cal        int    `json:"cal"`
	Pro        int    `json:"pro"`
	Vit        int    `json:"vit"`
	Store      int    `json:"store"`
	Water      int    `json:"water"`
	Space      int    `json:"space"`
	Pot        bool   `json:"pot"`
	Shade      bool   `json:"shade"`
	Grocery    string `json:"grocery,omitempty"`
	Slips      bool   `json:"slips"` // grown from rooted shoots rather than seed
}

type Zone struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	LastFrost  string `json:"lastFrost"`
	FirstFrost string `json:"firstFrost"`
}

type Data struct {
	Crops []Crop `json:"crops"`
	Zones []Zone `json:"zones"`
}

func Load() (*Data, error) {
	var d Data
	return &d, json.Unmarshal(catalog.CropData(), &d)
}

// Input describes the grower's situation.
type Input struct {
	Today      string   `json:"today"`      // YYYY-MM-DD
	Climate    string   `json:"climate"`    // "frost" or "frost-free"
	LastFrost  string   `json:"lastFrost"`  // MM-DD
	FirstFrost string   `json:"firstFrost"` // MM-DD
	South      bool     `json:"south"`      // southern hemisphere (frost-free climates)
	RainStart  int      `json:"rainStart"`  // month the rains begin, 0 if not rain-limited
	RainMonths int      `json:"rainMonths"`
	Space      string   `json:"space"`      // containers, bed, plot
	Water      string   `json:"water"`      // rain, limited, plenty
	Sun        string   `json:"sun"`        // full, part
	Protection string   `json:"protection"` // none, cover, frame, greenhouse
	Indoors    bool     `json:"indoors"`    // can start seedlings inside
	Seeds      string   `json:"seeds"`      // any, grocery, have
	Have       []string `json:"have"`       // crop ids, when Seeds is "have"
	Goal       string   `json:"goal"`       // quick, calories, nutrition, storage
}

type Suggestion struct {
	Crop    string `json:"crop"`
	Name    string `json:"name"`
	How     string `json:"how"`
	Until   string `json:"until"`
	From    string `json:"from,omitempty"`
	Ready   string `json:"ready"`
	Why     string `json:"why"`
	Grocery string `json:"grocery,omitempty"`
}

type Month struct {
	Label string   `json:"label"`
	Crops []string `json:"crops"`
}

type Plan struct {
	Phase    string       `json:"phase"`
	Detail   string       `json:"detail"`
	Season   int          `json:"seasonDays,omitempty"`
	Now      []Suggestion `json:"now"`
	Start    []Suggestion `json:"start"`
	Soon     []Suggestion `json:"soon"`
	Tasks    []string     `json:"tasks"`
	Strategy []string     `json:"strategy"`
	Months   []Month      `json:"months"`
}

const day = 24 * time.Hour

func weeks(n int) time.Duration { return time.Duration(n) * 7 * day }

type window struct {
	kind     string // sow, transplant, start
	from, to time.Time
}

func dateIn(year int, mmdd string) (time.Time, error) {
	t, err := time.Parse("2006-01-02", fmt.Sprintf("%04d-%s", year, mmdd))
	if err != nil {
		return t, fmt.Errorf("dates must look like MM-DD: %q", mmdd)
	}
	return t, nil
}

func (in Input) extension(c Crop) time.Duration {
	w := map[string]int{"cover": 2, "frame": 4, "greenhouse": 6}[in.Protection]
	if !c.Cool {
		w /= 2 // warm crops gain less from protection
	}
	return weeks(w)
}

func frostWindows(c Crop, in Input, last, first time.Time) []window {
	ext := in.extension(c)
	latestSow := first.Add(weeks(c.Tol) + ext - time.Duration(c.Days)*day - 14*day)
	var out []window
	if c.Garlic {
		if first.Sub(last) < 300*day {
			out = append(out, window{"sow", first.Add(-14 * day), first.Add(28 * day)})
		}
		return out
	}
	add := func(kind string, w []int, lead int) {
		if len(w) != 2 {
			return
		}
		from := last.Add(weeks(w[0]) - ext)
		to := last.Add(weeks(w[1]))
		// Warm crops can go in as long as they'll mature before frost.
		if !c.Cool || c.Succession || to.After(latestSow) {
			to = latestSow
		}
		if !to.Before(from) {
			out = append(out, window{kind, from, to})
			if lead > 0 {
				out = append(out, window{"start", from.Add(-weeks(lead)), to.Add(-weeks(lead))})
			}
		}
		if c.Fall {
			fallFrom := latestSow.Add(-42 * day)
			if end := last.Add(weeks(w[1] + 2)); fallFrom.Before(end) {
				fallFrom = end
			}
			if !latestSow.Before(fallFrom) {
				out = append(out, window{kind, fallFrom, latestSow})
				if lead > 0 {
					out = append(out, window{"start", fallFrom.Add(-weeks(lead)), latestSow.Add(-weeks(lead))})
				}
			}
		}
	}
	add("sow", c.Direct, 0)
	add("transplant", c.Transplant, c.Lead)
	return out
}

func frostFreeWindows(c Crop, in Input, year int) []window {
	mid := time.Date(year, 1, 15, 0, 0, 0, 0, time.UTC) // coolest part of the year
	if in.South {
		mid = time.Date(year, 7, 15, 0, 0, 0, 0, time.UTC)
	}
	kind, lead := "sow", 0
	if len(c.Direct) == 0 {
		kind, lead = "transplant", c.Lead
	}
	var from, to time.Time
	switch {
	case c.Garlic:
		return nil // needs a real winter
	case c.Cool:
		from, to = mid.Add(-weeks(10)), mid.Add(weeks(3))
	case in.Water == "rain" && in.RainStart > 0:
		from = time.Date(year, time.Month(in.RainStart), 1, 0, 0, 0, 0, time.UTC).Add(-7 * day)
		to = from.Add(weeks(7))
		if in.RainMonths > 0 && c.Days > in.RainMonths*30+21 {
			return nil
		}
	case c.Heat:
		from, to = mid.Add(weeks(6)), mid.Add(weeks(30))
	default: // warm, but struggles at the peak of the heat
		from, to = mid.Add(weeks(5)), mid.Add(weeks(16))
	}
	out := []window{{kind, from, to}}
	if lead > 0 {
		out = append(out, window{"start", from.Add(-weeks(lead)), to.Add(-weeks(lead))})
	}
	return out
}

func usable(c Crop, in Input) bool {
	if in.Space == "containers" && !c.Pot {
		return false
	}
	if in.Space == "bed" && c.Space >= 3 {
		return false
	}
	if in.Sun == "part" && !c.Shade {
		return false
	}
	switch in.Seeds {
	case "grocery":
		return c.Grocery != ""
	case "have":
		for _, id := range in.Have {
			if id == c.ID {
				return true
			}
		}
		return false
	}
	return true
}

func score(c Crop, in Input) int {
	s := 0
	switch in.Goal {
	case "calories":
		s = c.Cal*30 + c.Pro*10 + c.Store*5
	case "nutrition":
		s = c.Vit*20 + c.Pro*18 + c.Cal*5
	case "storage":
		s = c.Store*25 + c.Cal*10 + c.Pro*5
	default:
		s = 120 - c.Days
	}
	switch in.Water {
	case "rain":
		s -= (c.Water - 1) * 20
	case "limited":
		s -= (c.Water - 1) * 10
	}
	return s
}

var hows = map[string]string{"sow": "Plant outdoors", "transplant": "Set out seedlings", "start": "Start seeds indoors"}

// Make builds the plan.
func Make(d *Data, in Input) (*Plan, error) {
	today, err := time.Parse("2006-01-02", in.Today)
	if err != nil {
		return nil, fmt.Errorf("today must look like YYYY-MM-DD")
	}
	frost := in.Climate != "frost-free"
	y := today.Year()
	type cycle struct{ last, first time.Time }
	var cycles []cycle
	if frost {
		for _, yr := range []int{y - 1, y, y + 1} {
			last, err := dateIn(yr, in.LastFrost)
			if err != nil {
				return nil, err
			}
			first, err := dateIn(yr, in.FirstFrost)
			if err != nil {
				return nil, err
			}
			if !first.After(last) { // southern-hemisphere season crosses New Year
				first = first.AddDate(1, 0, 0)
			}
			cycles = append(cycles, cycle{last, first})
		}
	}
	windowsFor := func(c Crop) []window {
		var out []window
		if frost {
			for _, cy := range cycles {
				out = append(out, frostWindows(c, in, cy.last, cy.first)...)
			}
		} else {
			for _, yr := range []int{y - 1, y, y + 1} {
				out = append(out, frostFreeWindows(c, in, yr)...)
			}
		}
		return out
	}
	var crops []Crop
	for _, c := range d.Crops {
		if usable(c, in) {
			crops = append(crops, c)
		}
	}
	sort.SliceStable(crops, func(i, j int) bool { return score(crops[i], in) > score(crops[j], in) })

	suggest := func(c Crop, w window, start time.Time) Suggestion {
		grow := c.Days
		if w.kind == "start" {
			grow += c.Lead * 7
		}
		how := hows[w.kind]
		if c.Slips {
			how = map[string]string{"start": "Sprout slips indoors", "transplant": "Plant slips outdoors"}[w.kind]
		}
		s := Suggestion{Crop: c.ID, Name: c.Name, How: how, Until: w.to.Format("2006-01-02"), Ready: start.AddDate(0, 0, grow).Format("2006-01-02"), Why: reason(c, in)}
		if in.Seeds == "grocery" {
			s.Grocery = c.Grocery
		}
		return s
	}
	plantableOn := func(at time.Time) (now, start []Suggestion) {
		now, start = []Suggestion{}, []Suggestion{}
		for _, c := range crops {
			seen := map[string]bool{}
			for _, w := range windowsFor(c) {
				if at.Before(w.from) || at.After(w.to) || seen[w.kind] || (w.kind == "start" && !in.Indoors) {
					continue
				}
				seen[w.kind] = true
				if w.kind == "start" {
					start = append(start, suggest(c, w, at))
				} else if w.kind == "sow" || in.Indoors || in.Seeds == "any" {
					now = append(now, suggest(c, w, at))
				}
			}
		}
		return
	}
	p := &Plan{Now: []Suggestion{}, Start: []Suggestion{}, Soon: []Suggestion{}}
	p.Now, p.Start = plantableOn(today)
	busy := map[string]bool{}
	for _, s := range append(append([]Suggestion{}, p.Now...), p.Start...) {
		busy[s.Crop] = true
	}
	for _, c := range crops {
		if busy[c.ID] {
			continue
		}
		var best *window
		for _, w := range windowsFor(c) {
			w := w
			if w.kind == "start" && !in.Indoors {
				continue
			}
			if w.from.After(today) && w.from.Before(today.Add(weeks(12))) && (best == nil || w.from.Before(best.from)) {
				best = &w
			}
		}
		if best != nil {
			s := suggest(c, *best, best.from)
			s.From = best.from.Format("2006-01-02")
			p.Soon = append(p.Soon, s)
		}
	}
	sort.SliceStable(p.Soon, func(i, j int) bool { return p.Soon[i].From < p.Soon[j].From })
	for i := 0; i < 12; i++ {
		at := time.Date(today.Year(), today.Month()+time.Month(i), 15, 0, 0, 0, 0, time.UTC)
		now, _ := plantableOn(at)
		m := Month{Label: at.Format("Jan"), Crops: []string{}}
		for _, s := range now {
			if len(m.Crops) < 4 {
				m.Crops = append(m.Crops, s.Name)
			}
		}
		p.Months = append(p.Months, m)
	}
	phase(p, in, today, frost, func() (time.Time, time.Time) {
		best := cycles[0]
		for _, cy := range cycles { // the season this date belongs to, winter leading into spring
			if !today.Before(cy.last.Add(-weeks(20))) {
				best = cy
			}
		}
		return best.last, best.first
	})
	p.Strategy = strategy(in, p)
	return p, nil
}

func reason(c Crop, in Input) string {
	var bits []string
	switch {
	case c.Cal >= 3:
		bits = append(bits, "a top calorie crop")
	case c.Cal == 2:
		bits = append(bits, "good calories")
	}
	if c.Pro >= 2 {
		bits = append(bits, "strong protein")
	}
	if c.Vit >= 3 {
		bits = append(bits, "rich in vitamins")
	}
	if c.Store >= 3 {
		bits = append(bits, "stores for months")
	}
	if c.Days <= 45 {
		bits = append(bits, "fast")
	}
	if c.Water == 1 {
		bits = append(bits, "handles dry spells")
	}
	if c.Water == 3 && in.Water != "plenty" {
		bits = append(bits, "needs steady water")
	}
	if len(bits) == 0 {
		return "A dependable addition to the garden."
	}
	s := strings.Join(bits, ", ")
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

func phase(p *Plan, in Input, today time.Time, frost bool, season func() (time.Time, time.Time)) {
	if !frost {
		p.Phase, p.Detail = "Frost-free growing", "Timing here follows heat and rain rather than frost: cool-weather crops in the mildest months, heat-lovers for the rest."
		p.Tasks = []string{"Mulch heavily to hold moisture and keep soil cooler.", "Shade tender seedlings from the hottest sun.", "Plant again every few weeks so harvests overlap."}
		if in.Water == "rain" {
			p.Tasks = append(p.Tasks, "Prepare beds and store seed so you can plant as soon as the rains are dependable.")
		}
		return
	}
	last, first := season()
	p.Season = int(first.Sub(last).Hours() / 24)
	toLast := int(last.Sub(today).Hours() / 24 / 7)
	toFirst := int(first.Sub(today).Hours() / 24 / 7)
	switch {
	case toLast > 8:
		p.Phase, p.Detail = "Winter: plan and prepare", fmt.Sprintf("About %d weeks until your average last frost.", toLast)
		p.Tasks = []string{"Inventory seed and test old seed by sprouting ten in a damp towel.", "Sketch beds and rotate plant families away from last year's spots.", "Gather compost, mulch, stakes and containers.", "Grow sprouts or microgreens indoors for fresh food now, using clean seed and rinsing often."}
	case toLast > 2:
		p.Phase, p.Detail = "Early spring: cold-hardy crops", fmt.Sprintf("About %d weeks until your average last frost.", toLast)
		p.Tasks = []string{"Plant only when soil crumbles rather than clumps; working wet soil damages it.", "Add compost to beds.", "Keep row cover or old sheets ready for hard freezes."}
	case toLast >= -2:
		p.Phase, p.Detail = "Around last frost: watch the forecast", "An average date means frost still happens after it about half the time."
		p.Tasks = []string{"Harden off seedlings over a week before setting them out.", "Hold tender crops until the forecast is clear and the soil has warmed.", "Keep frost protection within reach."}
	case toFirst > 10:
		p.Phase, p.Detail = "Main growing season", fmt.Sprintf("About %d weeks until your average first frost.", toFirst)
		p.Tasks = []string{"Water deeply and mulch.", "Check plants for pests every few days.", "Plant again as beds open up."}
	case toFirst > 0:
		p.Phase, p.Detail = "Late season: plant for fall, start preserving", fmt.Sprintf("About %d weeks until your average first frost.", toFirst)
		p.Tasks = []string{"Clear finished crops and sow fast or frost-hardy ones.", "Dry, can or cure the surplus.", "Save seed from your best open-pollinated plants."}
	default:
		p.Phase, p.Detail = "After first frost: protect and prepare", "Hardy crops can keep going; everything else is finished for the year."
		p.Tasks = []string{"Harvest remaining tender crops and cure what stores.", "Cover beds with leaves or sow a cover crop if there's time.", "Record what worked while you still remember."}
	}
}

func strategy(in Input, p *Plan) []string {
	out := []string{}
	switch in.Space {
	case "containers":
		out = append(out, "In containers, choose the largest pots you can and water often, since they dry out fast.")
	case "plot":
		out = append(out, "With room to spare, give most of it to calorie crops and keep a small bed of greens close to the door.")
	}
	switch in.Water {
	case "rain":
		out = append(out, "Relying on rain, plant at the start of wet spells, space widely and mulch thickly.")
	case "limited":
		out = append(out, "With limited water, soak the root zone rather than the leaves, and save water for flowering and fruiting.")
	}
	switch in.Seeds {
	case "grocery":
		out = append(out, "Pantry seed is uneven. Sprout-test a few first and plant extra.")
	case "have":
		out = append(out, "Plant only part of any scarce seed, and let your best plants set seed for next time.")
	}
	if in.Sun == "part" {
		out = append(out, "In partial sun, leafy greens and many roots are your best bet; fruiting crops need more light.")
	}
	if !in.Indoors {
		out = append(out, "Without a place to start seedlings, favor crops sown directly in the ground.")
	}
	if in.Goal == "calories" {
		out = append(out, "A garden rarely covers all your calories at first, so keep stored staples while it grows.")
	}
	if len(p.Now)+len(p.Start) == 0 {
		out = append(out, "Nothing fits right now with these settings. Use the time to prepare, or widen your options above.")
	}
	return out
}
