package server

import (
	"math"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/library"
)

func TestPaceTracker(t *testing.T) {
	var p paceTracker
	t0 := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	if f, s := p.observe("names", 1000, t0); f != 0 || s != 0 {
		t.Fatalf("no estimate yet: %v %v", f, s)
	}
	// 10 units a second for 30 seconds: 700 left takes 70 more.
	for i := 1; i <= 15; i++ {
		p.observe("names", 1000-float64(i)*20, t0.Add(time.Duration(i)*2*time.Second))
	}
	f, s := p.observe("names", 700, t0.Add(30*time.Second))
	if math.Abs(f-0.3) > 0.01 || math.Abs(s-70) > 1 {
		t.Fatalf("got %v done, %v s left", f, s)
	}
	// The next pass starts afresh.
	if f, s := p.observe("headings", 5000, t0.Add(31*time.Second)); f != 0 || s != 0 || p.total != 5000 {
		t.Fatalf("new pass: %v %v %v", f, s, p.total)
	}
	// So does a pass that gains work, such as a newly installed collection.
	p.observe("headings", 4e9, t0.Add(60*time.Second))
	if p.observe("headings", 9e9, t0.Add(62*time.Second)); p.total != 9e9 || len(p.samples) != 1 {
		t.Fatalf("more work: %+v", p)
	}
}

func TestActivitiesListStepsAndHideFromPhones(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	done := s.track("startup", "Checking what's on the drive", "#/care")
	got := s.activities(time.Now(), s.house.open["default"])
	if len(got) != 1 || got[0].Title != "Checking what's on the drive" || got[0].State != "running" || got[0].Fraction != nil {
		t.Fatalf("%+v", got)
	}
	done()
	if got := s.activities(time.Now(), s.house.open["default"]); len(got) != 0 {
		t.Fatalf("finished steps go away: %+v", got)
	}
	h := s.Handler()
	if c := do(h, "GET", "/api/activity", "127.0.0.1:5000", "127.0.0.1:7878", true); c != 200 {
		t.Fatalf("local: %d", c)
	}
	if c := do(h, "GET", "/api/activity", "192.168.1.20:5000", "192.168.1.5:7878", true); c == 200 {
		t.Fatal("phones on the network don't see what this Mac is doing")
	}
}
