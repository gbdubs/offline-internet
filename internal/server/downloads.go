package server

import (
	"context"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/install"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
)

const (
	sampleEvery   = 2 * time.Second
	historyLength = 300 // ten minutes of samples
	downloadSlots = 2   // matches the download job manager
	// assumedVerifyRate is used until a checksum pass has been measured.
	assumedVerifyRate = 40e6
)

// SubmitInstall uses a separate local worker for bundled and cached sources.
func (s *Server) SubmitInstall(it *catalog.Item, title string, fn func(context.Context, *jobs.Job) error) *jobs.Job {
	submit := s.Jobs.Submit
	if install.Local(it) {
		submit = s.Jobs.SubmitLocal
	}
	return submit("install", it.ID, title, fn)
}

type rateSample struct {
	at      time.Time
	net     int64
	ark     int64
	drive   int64
	nanos   int64
	hasDisk bool
}

type rateTracker struct {
	mu      sync.Mutex
	samples []rateSample
	drive   string
	looked  bool
}

func (t *rateTracker) add(s rateSample) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.samples = append(t.samples, s)
	if len(t.samples) > historyLength+1 {
		t.samples = t.samples[len(t.samples)-historyLength-1:]
	}
}

func (t *rateTracker) snapshot() []rateSample {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]rateSample(nil), t.samples...)
}

// sampleRates records counters while downloads are in progress.
func (s *Server) sampleRates() {
	for range time.Tick(sampleEvery) {
		if !s.Jobs.Active() {
			s.rates.mu.Lock()
			s.rates.samples = nil // a new batch starts a new measurement
			s.rates.mu.Unlock()
			continue
		}
		s.rates.mu.Lock()
		if !s.rates.looked {
			s.rates.looked = true
			s.rates.drive = sysinfo.PhysicalDrive(s.Lib.Root)
		}
		drive := s.rates.drive
		s.rates.mu.Unlock()
		t := download.ReadTotals()
		sample := rateSample{at: time.Now(), net: t.NetBytes, ark: t.WrittenBytes}
		if drive != "" {
			if c, ok := sysinfo.ReadDriveCounters(drive); ok {
				sample.drive, sample.nanos, sample.hasDisk = c.BytesWritten, c.WriteNanos, true
			}
		}
		s.rates.add(sample)
	}
}

type ratePoint struct {
	At    int64   `json:"at"` // unix seconds
	Net   float64 `json:"net"`
	Drive float64 `json:"drive"`
}

type rates struct {
	net, ark, drive float64
	busy            float64
	measuredDrive   bool
	span            time.Duration
}

// rateOver averages the samples from the last window.
func rateOver(samples []rateSample, window time.Duration) rates {
	var r rates
	if len(samples) < 2 {
		return r
	}
	end := samples[len(samples)-1]
	start := samples[0]
	for _, x := range samples {
		if end.at.Sub(x.at) <= window {
			start = x
			break
		}
	}
	dt := end.at.Sub(start.at).Seconds()
	if dt <= 0 {
		return r
	}
	r.span = end.at.Sub(start.at)
	r.net = float64(end.net-start.net) / dt
	r.ark = float64(end.ark-start.ark) / dt
	if end.hasDisk && start.hasDisk {
		r.measuredDrive = true
		r.drive = float64(end.drive-start.drive) / dt
		r.busy = float64(end.nanos-start.nanos) / 1e9 / dt
	} else {
		r.drive = r.ark
	}
	return r
}

const saturatedBusy = 0.85

// driveSaturated means writes were queued nearly all the time. A low write rate
// alone proves nothing: macOS buffers data and flushes it in bursts.
func driveSaturated(r rates) bool { return r.measuredDrive && r.busy >= saturatedBusy }

// effectiveRate is the speed the whole pipeline can sustain.
func effectiveRate(r rates) float64 {
	if driveSaturated(r) && r.drive > 0 && r.drive < r.net {
		return r.drive
	}
	return r.net
}

// limitedBy names the bottleneck.
func limitedBy(r rates) string {
	switch {
	case r.net <= 0 && r.drive <= 0:
		return "waiting"
	case driveSaturated(r):
		return "drive"
	}
	return "network"
}

type workItem struct {
	id               string
	download, verify float64 // bytes still to fetch and to check
}

// projectFinish simulates the queue: a limited number of items run at once and
// share the download rate, and each is checksummed after it arrives. It returns
// seconds until each item is done.
func projectFinish(items []workItem, rate, verifyRate float64, slots int) map[string]float64 {
	out := map[string]float64{}
	if rate <= 0 || verifyRate <= 0 || slots < 1 {
		return out
	}
	type run struct{ workItem }
	var active []*run
	next, now := 0, 0.0
	for {
		for len(active) < slots && next < len(items) {
			active = append(active, &run{items[next]})
			next++
		}
		if len(active) == 0 {
			return out
		}
		fetching := 0
		for _, a := range active {
			if a.download > 0 {
				fetching++
			}
		}
		share := 0.0
		if fetching > 0 {
			share = rate / float64(fetching)
		}
		step := -1.0
		for _, a := range active {
			d := a.verify / verifyRate
			if a.download > 0 {
				d = a.download / share
			}
			if step < 0 || d < step {
				step = d
			}
		}
		now += step
		remain := active[:0]
		for _, a := range active {
			if a.download > 0 {
				a.download -= share * step
				if a.download < 1 {
					a.download = 0
				}
			} else {
				a.verify -= verifyRate * step
			}
			if a.download <= 0 && a.verify < 1 {
				out[a.id] = now
			} else {
				remain = append(remain, a)
			}
		}
		active = remain
	}
}

type queueItem struct {
	local    bool
	Internet bool    `json:"internet"`
	ID       string  `json:"id"`
	Key      string  `json:"key"`
	Title    string  `json:"title"`
	State    string  `json:"state"`
	Phase    string  `json:"phase,omitempty"`
	Size     int64   `json:"size"`
	Done     int64   `json:"done"`
	Speed    float64 `json:"speed"`
	Message  string  `json:"message,omitempty"`
	Error    string  `json:"error,omitempty"`
	Finished string  `json:"finished,omitempty"`
	Seconds  float64 `json:"seconds,omitempty"` // projected time until complete
}

func (s *Server) apiDownloads(w http.ResponseWriter, r *http.Request) (any, error) {
	cat := s.catalog()
	var queue []queueItem
	for _, j := range s.Jobs.List() {
		if j.Kind != "install" {
			continue
		}
		q := queueItem{local: j.Local, Internet: s.requiresInternet(j), ID: j.ID, Key: j.Key, Title: j.Title, State: j.State, Phase: j.Phase, Size: j.Total, Done: j.Done, Speed: j.Speed, Message: j.Message, Error: j.Error}
		if it := cat.Item(j.Key); it != nil && (q.Size == 0 || j.State == jobs.Queued) {
			q.Size = it.Size
		}
		if j.State == jobs.Done {
			q.Done, q.Finished = q.Size, j.Finished.Format(time.RFC3339)
		}
		queue = append(queue, q)
	}
	rank := map[string]int{jobs.Running: 0, jobs.Queued: 1, jobs.Failed: 2, jobs.Canceled: 3, jobs.Done: 4}
	sort.SliceStable(queue, func(i, j int) bool { return rank[queue[i].State] < rank[queue[j].State] })

	samples := s.rates.snapshot()
	now, flush, recent, long := rateOver(samples, 8*time.Second), rateOver(samples, 30*time.Second), rateOver(samples, 60*time.Second), rateOver(samples, 5*time.Minute)
	verifyRate := float64(assumedVerifyRate)
	if t := download.ReadTotals(); t.VerifyNanos > 1e9 {
		verifyRate = float64(t.VerifiedBytes) / (float64(t.VerifyNanos) / 1e9)
	}
	var work []workItem
	var total, done int64
	for _, q := range queue {
		total += q.Size
		done += q.Done
		if !q.local && (q.State == jobs.Running || q.State == jobs.Queued) {
			left := max(q.Size-q.Done, 0)
			check := float64(q.Size)
			if q.Phase == "verifying" {
				left, check = 0, float64(max(q.Size-q.Done, 1))
			}
			work = append(work, workItem{q.ID, float64(left), check})
		}
	}
	projection := map[string]any{"ready": false}
	if rate := effectiveRate(long); len(work) > 0 && long.span >= 20*time.Second && rate > 0 {
		base := projectFinish(work, rate, verifyRate, downloadSlots)
		last := func(m map[string]float64) (v float64) {
			for _, x := range m {
				v = max(v, x)
			}
			return
		}
		lo, hi := rate, rate
		if f := effectiveRate(recent); f > 0 {
			lo, hi = min(lo, f), max(hi, f)
		}
		for i := range queue {
			queue[i].Seconds = base[queue[i].ID]
		}
		secs := last(base)
		projection = map[string]any{"ready": true, "seconds": secs, "finishAt": time.Now().Add(time.Duration(secs) * time.Second).Format(time.RFC3339),
			"fastest": last(projectFinish(work, hi*1.1, verifyRate, downloadSlots)), "slowest": last(projectFinish(work, lo*0.85, verifyRate, downloadSlots)), "rate": rate}
	}
	history := make([]ratePoint, 0, len(samples))
	for i := 1; i < len(samples); i++ {
		r := rateOver(samples[max(i-5, 0):i+1], time.Minute) // smooth flush bursts
		history = append(history, ratePoint{samples[i].at.Unix(), r.net, r.drive})
	}
	if queue == nil {
		queue = []queueItem{}
	}
	return map[string]any{
		"now": map[string]any{"net": now.net, "drive": flush.drive, "ark": now.ark, "busy": flush.busy, "driveMeasured": flush.measuredDrive,
			"limitedBy": limitedBy(recent), "verifyRate": verifyRate},
		"totalBytes": total, "doneBytes": done, "projection": projection, "history": history, "queue": queue,
		"active": s.Jobs.Active(),
	}, nil
}

func (s *Server) apiDownloadsPause(w http.ResponseWriter, r *http.Request) (any, error) {
	for _, j := range s.Jobs.List() {
		if j.Kind == "install" && (j.State == jobs.Queued || j.State == jobs.Running) {
			s.Jobs.Cancel(j.ID)
		}
	}
	return map[string]bool{"ok": true}, nil
}

func (s *Server) apiDownloadsResume(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.offline() {
		return nil, errOffline
	}
	for _, j := range s.Jobs.List() {
		if j.Kind == "install" && (j.State == jobs.Canceled || j.State == jobs.Failed) {
			s.Jobs.Retry(j.ID)
		}
	}
	return map[string]bool{"ok": true}, nil
}
