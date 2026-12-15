package server

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/jobs"
)

// Activity is something Ark is doing in the background, shown in the top bar
// while it lasts: downloads, copies, building the search index, loading the
// AI model, starting up.
type Activity struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Title    string   `json:"title"`
	Detail   string   `json:"detail,omitempty"`
	State    string   `json:"state"`              // running, queued, waiting
	Fraction *float64 `json:"fraction,omitempty"` // 0 to 1; absent when it can't be known
	Done     int64    `json:"done,omitempty"`
	Total    int64    `json:"total,omitempty"`
	Unit     string   `json:"unit,omitempty"`    // "bytes" when Done and Total are sizes
	Seconds  float64  `json:"seconds,omitempty"` // expected time left, 0 when unknown
	Guess    bool     `json:"guess,omitempty"`   // Seconds is a rough expectation, not a measurement
	Elapsed  float64  `json:"elapsed,omitempty"`
	Link     string   `json:"link,omitempty"`   // where to see more
	Cancel   string   `json:"cancel,omitempty"` // a job that can be stopped
}

// activityState holds what other code doesn't already track: steps under way,
// and the search index's pace, to estimate how long it has left.
type activityState struct {
	mu    sync.Mutex
	steps map[string]step
	next  int
	index paceTracker
	// passages is the same for the passage index.
	passages paceTracker
}

type step struct {
	kind, title, link, profile string
	since                      time.Time
}

// track records a step until the returned function is called.
func (s *Server) track(kind, title, link string) (done func()) {
	return s.trackFor("", kind, title, link)
}
func (s *Server) trackFor(profile, kind, title, link string) func() {
	a := &s.activityState
	a.mu.Lock()
	if a.steps == nil {
		a.steps = map[string]step{}
	}
	a.next++
	id := fmt.Sprintf("%s-%d", kind, a.next)
	a.steps[id] = step{kind, title, link, profile, time.Now()}
	a.mu.Unlock()
	return func() {
		a.mu.Lock()
		delete(a.steps, id)
		a.mu.Unlock()
	}
}

// paceTracker estimates time left from how fast an amount of remaining work
// has been falling.
type paceTracker struct {
	key     string
	total   float64
	samples []paceSample
}

type paceSample struct {
	at   time.Time
	left float64
}

// observe records the work left and returns the share done and the seconds
// left, or 0 seconds until there's enough to go on.
func (p *paceTracker) observe(key string, left float64, now time.Time) (fraction, seconds float64) {
	if key != p.key || (len(p.samples) > 0 && left > p.samples[len(p.samples)-1].left*1.05+1e6) {
		*p = paceTracker{key: key, total: left} // a new pass, or more work arrived
	}
	p.total = max(p.total, left)
	if n := len(p.samples); n == 0 || now.Sub(p.samples[n-1].at) >= 2*time.Second {
		p.samples = append(p.samples, paceSample{now, left})
	}
	for len(p.samples) > 2 && now.Sub(p.samples[0].at) > 10*time.Minute {
		p.samples = p.samples[1:]
	}
	if p.total > 0 {
		fraction = 1 - left/p.total
	}
	first := p.samples[0]
	if span := now.Sub(first.at).Seconds(); span >= 20 && first.left > left {
		seconds = left / ((first.left - left) / span)
	}
	return fraction, seconds
}

func ptr(f float64) *float64 {
	f = min(max(f, 0), 1)
	return &f
}

// assumedModelRate is how fast a model is read before one load has been
// timed: about what a USB 3 drive manages.
const assumedModelRate = 250e6

func (s *Server) apiActivity(w http.ResponseWriter, r *http.Request) (any, error) {
	items := s.activities(time.Now(), person(r))
	return map[string]any{"items": items, "count": len(items), "unreadChats": person(r).chats.Unread()}, nil
}

func (s *Server) activities(now time.Time, p *personal) []Activity {
	out := []Activity{}

	// Steps such as starting up, or the assistant writing an answer.
	s.activityState.mu.Lock()
	for id, st := range s.activityState.steps {
		if st.profile != "" && st.profile != p.id {
			continue
		}
		out = append(out, Activity{ID: id, Kind: st.kind, Title: st.title, State: "running", Elapsed: now.Sub(st.since).Seconds(), Link: st.link})
	}
	s.activityState.mu.Unlock()

	if n := p.chats.Waiting(); n > 0 {
		out = append(out, Activity{ID: "chat-queue", Kind: "assistant", Title: fmt.Sprintf("%d %s waiting to be answered", n, map[bool]string{true: "question", false: "questions"}[n == 1]), State: "queued", Link: "#/ask"})
	}
	out = append(out, s.downloadActivities()...)
	out = append(out, s.jobActivities(now)...)
	out = append(out, s.indexActivity(now)...)
	out = append(out, s.passageActivity(now)...)
	for what, since := range findex.Preparing() {
		out = append(out, Activity{ID: "prep-" + what, Kind: "map", Title: what, State: "running", Elapsed: now.Sub(since).Seconds(), Link: "#/maps"})
	}

	// The AI model, while it loads into memory.
	if st := s.LLM.Status(); st.Loading != "" {
		a := Activity{ID: "model", Kind: "model", Title: "Loading the AI model", Detail: st.Loading, State: "running", Link: "#/ask"}
		if !st.LoadingSince.IsZero() {
			a.Elapsed = now.Sub(st.LoadingSince).Seconds()
		}
		if st.LoadingBytes > 0 {
			rate, guess := st.LoadRate, false
			if rate <= 0 {
				rate, guess = assumedModelRate, true
			}
			expect := float64(st.LoadingBytes) / rate
			a.Fraction, a.Guess = ptr(min(a.Elapsed/expect, 0.97)), true
			a.Seconds = max(expect-a.Elapsed, 1)
			if a.Elapsed > expect*1.5 {
				a.Detail += " · taking longer than usual"
			} else if !guess {
				a.Detail += fmt.Sprintf(" · took %s last time", roughDuration(expect))
			}
		}
		out = append(out, a)
	}

	// The archive reader, while it starts.
	if running, _, kerr, _ := s.Kiwix.Status(); !running && kerr == "" && len(s.Lib.FilesOfKind(catalog.KindZIM)) > 0 {
		out = append(out, Activity{ID: "kiwix", Kind: "library", Title: "Opening your collections", Detail: "Starting the reader for archives", State: "running", Link: "#/library"})
	}

	// A GPS receiver being looked for, or waiting for satellites.
	switch g := s.GPS.Peek(); g.State {
	case "searching":
		out = append(out, Activity{ID: "gps", Kind: "gps", Title: "Looking for a GPS receiver", Detail: g.Message, State: "running", Link: "#/maps"})
	case "waiting":
		d := "Satellites take a minute or two to find, longer indoors"
		if g.InView > 0 {
			d = fmt.Sprintf("%d satellites in view; a position needs a few more", g.InView)
		}
		out = append(out, Activity{ID: "gps", Kind: "gps", Title: "Finding your position", Detail: d, State: "running", Link: "#/maps"})
	}

	// Workshop steps.
	for _, p := range s.Workshop.Projects() {
		if t := s.Workshop.TaskFor(p.ID); t != nil && t.State == "running" {
			verb := "Building"
			if t.Kind == "check" {
				verb = "Checking"
			}
			out = append(out, Activity{ID: "workshop-" + p.ID, Kind: "workshop", Title: verb + " " + p.Name, Detail: lastLine(t.Log), State: "running", Link: "#/workshop"})
		}
	}

	order := map[string]int{"running": 0, "waiting": 1, "queued": 2}
	sort.SliceStable(out, func(i, j int) bool {
		if order[out[i].State] != order[out[j].State] {
			return order[out[i].State] < order[out[j].State]
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// downloadActivities lists downloads with the times the downloads screen
// projects, grouping what is still waiting its turn.
func (s *Server) downloadActivities() []Activity {
	res, err := s.apiDownloads(nil, nil)
	m, _ := res.(map[string]any)
	queue, _ := m["queue"].([]queueItem)
	if err != nil || len(queue) == 0 {
		return nil
	}
	var out []Activity
	var waiting int
	var waitingBytes int64
	var lastSecs float64
	for _, q := range queue {
		switch q.State {
		case jobs.Running:
			title := "Downloading " + q.Title
			if q.Phase == "verifying" {
				title = "Checking " + q.Title
			}
			a := Activity{ID: "dl-" + q.ID, Kind: "download", Title: title, State: "running", Done: q.Done, Total: q.Size, Unit: "bytes", Seconds: q.Seconds, Link: "#/downloads", Cancel: q.ID}
			if q.Size > 0 {
				a.Fraction = ptr(float64(q.Done) / float64(q.Size))
			}
			if q.Message != "" {
				a.Detail = q.Message
			}
			out = append(out, a)
		case jobs.Queued:
			waiting++
			waitingBytes += q.Size
			lastSecs = max(lastSecs, q.Seconds)
		}
	}
	if waiting > 0 {
		title := "1 more download waiting"
		if waiting > 1 {
			title = fmt.Sprintf("%d more downloads waiting", waiting)
		}
		out = append(out, Activity{ID: "dl-queued", Kind: "download", Title: title, Detail: "Starts when one finishes", State: "queued", Total: waitingBytes, Unit: "bytes", Seconds: lastSecs, Link: "#/downloads"})
	}
	return out
}

// jobActivities lists copies, updates, checks and repairs.
func (s *Server) jobActivities(now time.Time) []Activity {
	var out []Activity
	verbs := map[string]string{"land": "Copying %s to this Mac", "update": "Updating %s", "app-update": "Updating to %s", "verify": "%s", "repair": "%s", "clone": "%s"}
	links := map[string]string{"land": "#/land", "clone": "#/copy"}
	for _, j := range append(s.Jobs.List(), s.Land.List()...) {
		if j.Kind == "install" || (j.State != jobs.Running && j.State != jobs.Queued) {
			continue
		}
		verb := verbs[j.Kind]
		if verb == "" {
			verb = "%s"
		}
		a := Activity{ID: "job-" + j.ID, Kind: j.Kind, Title: fmt.Sprintf(verb, j.Title), Detail: firstNonEmpty(j.Message, j.Phase), State: j.State, Done: j.Done, Total: j.Total, Unit: "bytes", Cancel: j.ID, Link: links[j.Kind]}
		if a.Link == "" {
			a.Link = "#/care"
		}
		if j.Total > 0 {
			a.Fraction = ptr(float64(j.Done) / float64(j.Total))
			if j.Speed > 0 {
				a.Seconds = float64(j.Total-j.Done) / j.Speed
			}
		}
		if j.State == jobs.Running {
			a.Elapsed = now.Sub(j.Created).Seconds()
		}
		out = append(out, a)
	}
	return out
}

// indexActivity describes the search index while it's being built.
func (s *Server) indexActivity(now time.Time) []Activity {
	st := s.Find.Status()
	if st.Pass == "" && st.Building == "" {
		return nil
	}
	a := Activity{ID: "index", Kind: "index", State: "running", Link: "#/care"}
	switch st.Pass {
	case "headings":
		a.Title = "Adding section headings to search"
	default:
		a.Title = "Building the search index"
	}
	var parts []string
	if st.Archives > 0 && st.PassCount > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d collections left", st.PassCount, st.Archives))
	}
	if st.Building != "" {
		name := st.Building
		if st.Stage != "" {
			name += " (" + strings.ToLower(st.Stage) + ")"
		}
		parts = append(parts, fmt.Sprintf("now %s, %d%%", name, int(st.Progress*100)))
	}
	if st.Paused != "" && st.Building == "" {
		a.State = "waiting"
		parts = append(parts, st.Paused)
	}
	a.Detail = strings.Join(parts, " · ")
	left := float64(st.PassLeft) - st.Progress*float64(st.Size)
	s.activityState.mu.Lock()
	f, secs := s.activityState.index.observe(st.Pass, max(left, 0), now)
	s.activityState.mu.Unlock()
	if st.PassLeft > 0 {
		a.Fraction = ptr(f)
		a.Seconds = secs
	}
	return []Activity{a}
}

// assistantAnswering reports whether the assistant is writing an answer.
func (s *Server) assistantAnswering() bool {
	a := &s.activityState
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, st := range a.steps {
		if st.kind == "assistant" {
			return true
		}
	}
	return false
}

// passageActivity reports the passage index being built for the assistant:
// one task for all the collections chosen, with how far along they are
// together and about how long is left.
func (s *Server) passageActivity(now time.Time) []Activity {
	st := s.Passages.Status()
	if st.Fetching != "" {
		return []Activity{{ID: "passages", Kind: "index", Title: "Downloading a passage index", Detail: st.Fetching, State: "running", Link: "#/care"}}
	}
	if st.Chosen == 0 || s.Lib.Settings().PassageIndex == passagesOff {
		return nil // nothing to do, or paused by its owner
	}
	a := Activity{ID: "passages", Kind: "index", Title: "Building the passage index", State: "running", Link: "#/care", Cancel: "passages"}
	var parts []string
	for _, b := range st.Books {
		if b.Building {
			now := fmt.Sprintf("now %s, %s passages", b.Title, commas(b.Passages))
			if b.Estimate > b.Passages {
				now = fmt.Sprintf("now %s, %s of about %s passages", b.Title, commas(b.Passages), commas(b.Estimate))
			}
			parts = append(parts, now)
		}
	}
	if st.Chosen > 1 {
		parts = append(parts, fmt.Sprintf("%d collections left", st.Chosen))
	}
	if st.Waiting {
		a.State = "waiting"
		parts = append(parts, "waiting for other work to finish")
	}
	a.Detail = strings.Join(parts, " · ")
	s.activityState.mu.Lock()
	_, secs := s.activityState.passages.observe("passages", float64(st.Left), now)
	s.activityState.mu.Unlock()
	if st.Left > 0 {
		// How far along the chosen collections are in all, counting what was
		// read before Ark was last opened.
		a.Fraction = ptr(float64(st.Read) / float64(st.Read+st.Left))
		a.Seconds = secs
		speed := st.Rate // as the passage index card reckons it
		if speed == 0 {
			speed = st.Speed
		}
		if secs == 0 && speed > 0 && !st.Waiting { // not watched for long enough yet: go by this Mac's measured speed
			a.Seconds, a.Guess = float64(st.Left)/speed, true
		}
	}
	return []Activity{a}
}

// commas writes a count with thousands separators.
func commas(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	l := strings.TrimSpace(lines[len(lines)-1])
	if len(l) > 120 {
		l = l[:117] + "…"
	}
	return l
}

func roughDuration(secs float64) string {
	switch {
	case secs < 60:
		return fmt.Sprintf("%d seconds", max(int(secs), 1))
	case secs < 3600:
		return fmt.Sprintf("%d minutes", int(secs/60+0.5))
	}
	return fmt.Sprintf("%.1f hours", secs/3600)
}
