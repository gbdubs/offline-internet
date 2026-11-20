package gps

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Status is what the map shows about the receiver.
type Status struct {
	State   string `json:"state"` // off, searching, waiting, fix
	Port    string `json:"port,omitempty"`
	Fix     *Fix   `json:"fix,omitempty"`
	InView  int    `json:"inView,omitempty"`
	Message string `json:"message,omitempty"`
}

// Manager finds a receiver and keeps its latest position. It runs only while
// the map is asking, so the device is free for other apps otherwise.
type Manager struct {
	mu     sync.Mutex
	status Status
	fix    Fix
	stop   context.CancelFunc
	asked  time.Time
}

// Ports lists serial devices that could be a GPS receiver.
func Ports() []string {
	var out []string
	if p := os.Getenv("ARK_GPS_PORT"); p != "" {
		out = append(out, p)
	}
	for _, pattern := range []string{"/dev/cu.usbmodem*", "/dev/cu.usbserial*", "/dev/cu.SLAB_USBtoUART*", "/dev/cu.wchusbserial*", "/dev/cu.PL2303*", "/dev/ttyACM*", "/dev/ttyUSB*"} {
		m, _ := filepath.Glob(pattern)
		out = append(out, m...)
	}
	sort.Strings(out[min(1, len(out)):])
	return out
}

// Status reports the receiver, starting to look for one if needed.
// Peek reports the status without starting the receiver or keeping it running.
func (m *Manager) Peek() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stop == nil {
		return Status{State: "off"}
	}
	return m.status
}

func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked = time.Now()
	if m.stop == nil {
		ctx, cancel := context.WithCancel(context.Background())
		m.stop = cancel
		m.status = Status{State: "searching"}
		go m.run(ctx)
	}
	s := m.status
	if m.fix.Got.IsZero() || time.Since(m.fix.Got) > 15*time.Second {
		if s.State == "fix" {
			s.State = "waiting"
		}
	} else {
		f := m.fix
		s.Fix = &f
	}
	return s
}

// Stop releases the receiver.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stop != nil {
		m.stop()
		m.stop = nil
	}
	m.status = Status{State: "off"}
}

func (m *Manager) set(fn func(*Status)) {
	m.mu.Lock()
	fn(&m.status)
	m.mu.Unlock()
}

func (m *Manager) run(ctx context.Context) {
	idle := time.NewTicker(5 * time.Second)
	defer idle.Stop()
	for ctx.Err() == nil {
		found := false
		for _, p := range Ports() {
			if ctx.Err() != nil {
				return
			}
			if m.tryPort(ctx, p) {
				found = true
			}
		}
		if !found {
			m.set(func(s *Status) {
				s.State, s.Port, s.Message = "searching", "", "No GPS receiver found. Plug one in; Ark will notice it."
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		m.mu.Lock()
		quiet := time.Since(m.asked) > 45*time.Second
		m.mu.Unlock()
		if quiet {
			m.Stop()
			return
		}
	}
}

var errQuiet = errors.New("no position data")

// tryPort reads one device for as long as it keeps sending position sentences.
func (m *Manager) tryPort(ctx context.Context, path string) bool {
	port, err := openSerial(path)
	if err != nil {
		return false
	}
	defer port.Close()
	go func() { <-ctx.Done(); port.Close() }()
	r := bufio.NewReaderSize(port, 4096)
	valid := false
	started, heard := time.Now(), time.Now()
	for ctx.Err() == nil {
		line, err := r.ReadString('\n')
		if err != nil {
			// Receivers send about once a second; allow a few quiet seconds.
			if errors.Is(err, errTimeout) && time.Since(heard) < 6*time.Second || !valid && errors.Is(err, io.EOF) && time.Since(started) < 4*time.Second {
				if line != "" {
					r = bufio.NewReaderSize(io.MultiReader(strings.NewReader(line), port), 4096)
				}
				continue
			}
			break
		}
		heard = time.Now()
		fields, ok := validSentence(line)
		if !ok {
			if !valid && time.Since(started) > 4*time.Second {
				break // not a GPS receiver
			}
			continue
		}
		if !valid {
			valid = true
			m.set(func(s *Status) { s.State, s.Port, s.Message = "waiting", path, "" })
		}
		m.mu.Lock()
		if m.fix.apply(fields, time.Now()) {
			m.status.State = "fix"
		}
		m.status.InView = m.fix.InView
		quiet := time.Since(m.asked) > 45*time.Second
		m.mu.Unlock()
		if quiet {
			break
		}
	}
	if valid {
		m.set(func(s *Status) {
			s.State, s.Message = "searching", "The GPS receiver stopped sending. Check its cable."
		})
	}
	return valid
}
