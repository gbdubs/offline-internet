package server

import (
	"math"
	"testing"
	"time"
)

func near(a, b float64) bool { return math.Abs(a-b) < 0.5 }

func TestProjectFinishSharesRateAcrossSlots(t *testing.T) {
	got := projectFinish([]workItem{{"a", 100, 0}, {"b", 100, 0}, {"c", 100, 0}}, 10, 1000, 2)
	// a and b share 10/s and end at 20s; c then gets all 10/s for 10s.
	if !near(got["a"], 20) || !near(got["b"], 20) || !near(got["c"], 30) {
		t.Errorf("%v", got)
	}
}

func TestProjectFinishIncludesVerification(t *testing.T) {
	got := projectFinish([]workItem{{"a", 100, 100}}, 10, 5, 2)
	if !near(got["a"], 30) {
		t.Errorf("%v", got)
	}
	got = projectFinish([]workItem{{"checking", 0, 50}, {"next", 10, 0}}, 10, 5, 1)
	if !near(got["checking"], 10) || !near(got["next"], 11) {
		t.Errorf("%v", got)
	}
	if len(projectFinish([]workItem{{"a", 1, 1}}, 0, 5, 2)) != 0 {
		t.Error("no rate means no projection")
	}
}

func TestRatesAndBottleneck(t *testing.T) {
	t0 := time.Unix(1000, 0)
	s := []rateSample{
		{at: t0, net: 0, ark: 0, drive: 0, nanos: 0, hasDisk: true},
		{at: t0.Add(10 * time.Second), net: 400e6, ark: 400e6, drive: 100e6, nanos: 40e9, hasDisk: true},
	}
	r := rateOver(s, time.Minute)
	if !near(r.net, 40e6) || !near(r.drive, 10e6) || !near(r.busy, 4) {
		t.Fatalf("%+v", r)
	}
	if limitedBy(r) != "drive" || !near(effectiveRate(r), 10e6) {
		t.Errorf("slow stick: %s %v", limitedBy(r), effectiveRate(r))
	}
	fast := rates{net: 5e6, drive: 5e6, busy: 0.1, measuredDrive: true}
	if limitedBy(fast) != "network" || !near(effectiveRate(fast), 5e6) {
		t.Errorf("slow network: %s", limitedBy(fast))
	}
	if limitedBy(rates{}) != "waiting" {
		t.Error("idle")
	}
	buffering := rates{net: 8e6, drive: 0, busy: 0.02, measuredDrive: true}
	if limitedBy(buffering) != "network" || !near(effectiveRate(buffering), 8e6) {
		t.Errorf("a flush pause isn't a slow drive: %s", limitedBy(buffering))
	}
	unknown := rateOver([]rateSample{{at: t0}, {at: t0.Add(time.Second), net: 10, ark: 10}}, time.Minute)
	if unknown.measuredDrive || !near(unknown.drive, 10) {
		t.Errorf("fallback: %+v", unknown)
	}
}
