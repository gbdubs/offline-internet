// Package jobs runs long background tasks (downloads, clones) and tracks their progress.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

const (
	Queued   = "queued"
	Running  = "running"
	Done     = "done"
	Failed   = "failed"
	Canceled = "canceled"
)

// Info is a point-in-time view of a job.
type Info struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Key      string    `json:"key"`            // dedupe key, e.g. item id
	Also     []string  `json:"also,omitempty"` // other items produced by the same download
	Title    string    `json:"title"`
	State    string    `json:"state"`
	Phase    string    `json:"phase,omitempty"`
	Done     int64     `json:"done"`
	Total    int64     `json:"total"`
	Speed    float64   `json:"speed"` // bytes/sec
	Message  string    `json:"message,omitempty"`
	Error    string    `json:"error,omitempty"`
	Created  time.Time `json:"created"`
	Finished time.Time `json:"finished,omitempty"`
}

type Job struct {
	Info
	fn       func(ctx context.Context, j *Job) error
	cancel   context.CancelFunc
	mu       sync.Mutex
	lastT    time.Time
	lastDone int64
}

// Update reports progress. Safe to call from any goroutine.
func (j *Job) Update(done, total int64, phase string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	if phase != j.Phase {
		j.lastT, j.lastDone, j.Speed = now, done, 0
	} else if dt := now.Sub(j.lastT).Seconds(); dt >= 1 {
		inst := float64(done-j.lastDone) / dt
		if j.Speed == 0 {
			j.Speed = inst
		} else {
			j.Speed = 0.6*j.Speed + 0.4*inst
		}
		j.lastT, j.lastDone = now, done
	}
	if total > 0 && done > total {
		done = total // racing duplicate chunks can briefly over-count
	}
	j.Done, j.Total, j.Phase = done, total, phase
}

func (j *Job) SetMessage(msg string) {
	j.mu.Lock()
	j.Message = msg
	j.mu.Unlock()
}

func (j *Job) snapshot() Info {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.Info
}

type Manager struct {
	mu    sync.Mutex
	jobs  []*Job
	queue chan *Job
	seq   atomic.Int64
	// Prefix starts job IDs, keeping them unique across managers (default "j").
	Prefix string
	// OnFinish is called after every job completes (successfully or not).
	OnFinish func(j *Job)
}

func NewManager(parallel int) *Manager {
	m := &Manager{queue: make(chan *Job, 4096)}
	for i := 0; i < parallel; i++ {
		go m.worker()
	}
	return m
}

func (m *Manager) worker() {
	for j := range m.queue {
		j.mu.Lock()
		if j.State != Queued {
			j.mu.Unlock()
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		j.cancel = cancel
		j.State = Running
		j.mu.Unlock()

		err := safeRun(ctx, j)
		cancel()

		j.mu.Lock()
		j.Finished = time.Now()
		switch {
		case err == nil:
			j.State = Done
			j.Speed = 0
		case errors.Is(err, context.Canceled):
			j.State = Canceled
		default:
			j.State = Failed
			j.Error = err.Error()
		}
		j.mu.Unlock()
		if m.OnFinish != nil {
			m.OnFinish(j)
		}
	}
}

func safeRun(ctx context.Context, j *Job) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("internal error: %v", r)
		}
	}()
	return j.fn(ctx, j)
}

// Submit queues a job. If an unfinished job with the same key exists it is returned instead.
func (m *Manager) Submit(kind, key, title string, fn func(ctx context.Context, j *Job) error, also ...string) *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		j.mu.Lock()
		overlap := j.Key == key || slices.Contains(j.Also, key) || slices.Contains(also, j.Key)
		active := overlap && (j.State == Queued || j.State == Running)
		j.mu.Unlock()
		if active {
			return j
		}
	}
	prefix := m.Prefix
	if prefix == "" {
		prefix = "j"
	}
	j := &Job{Info: Info{ID: fmt.Sprintf("%s%d", prefix, m.seq.Add(1)), Kind: kind, Key: key, Also: also, Title: title,
		State: Queued, Created: time.Now()}, fn: fn}
	m.jobs = append(m.jobs, j)
	m.queue <- j
	return j
}

func (m *Manager) Cancel(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.ID == id {
			j.mu.Lock()
			switch j.State {
			case Queued:
				j.State = Canceled
				j.Finished = time.Now()
			case Running:
				if j.cancel != nil {
					j.cancel()
				}
			}
			j.mu.Unlock()
			return true
		}
	}
	return false
}

// Retry re-queues a failed or canceled job.
func (m *Manager) Retry(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.ID == id {
			j.mu.Lock()
			ok := j.State == Failed || j.State == Canceled
			if ok {
				j.State, j.Error, j.Finished = Queued, "", time.Time{}
			}
			j.mu.Unlock()
			if ok {
				m.queue <- j
			}
			return ok
		}
	}
	return false
}

func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Info, 0, len(m.jobs))
	for _, j := range m.jobs {
		out = append(out, j.snapshot())
	}
	return out
}

func (m *Manager) Get(id string) (Info, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.ID == id {
			return j.snapshot(), true
		}
	}
	return Info{}, false
}

// ClearFinished drops completed and canceled jobs from the list (failed ones stay so they can be retried).
func (m *Manager) ClearFinished() {
	m.mu.Lock()
	defer m.mu.Unlock()
	keep := m.jobs[:0]
	for _, j := range m.jobs {
		j.mu.Lock()
		st := j.State
		j.mu.Unlock()
		if st == Queued || st == Running || st == Failed {
			keep = append(keep, j)
		}
	}
	m.jobs = keep
}

// RetryFailed re-queues every failed job, e.g. after a drive comes back.
func (m *Manager) RetryFailed() {
	for _, j := range m.List() {
		if j.State == Failed {
			m.Retry(j.ID)
		}
	}
}

// Active reports whether any job is queued or running.
func (m *Manager) Active() bool {
	for _, j := range m.List() {
		if j.State == Queued || j.State == Running {
			return true
		}
	}
	return false
}
