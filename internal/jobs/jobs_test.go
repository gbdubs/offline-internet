package jobs

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestEstimatedProgressUsesActualSpeed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var j Job
		j.UpdateTransfer(0, 1000, 0, "downloading")
		time.Sleep(2 * time.Second)
		j.UpdateTransfer(500, 1000, 120, "downloading")
		if j.Done != 500 || j.Speed != 60 {
			t.Fatal(j.Info)
		}
	})
}

func TestLocalRetryKeepsItsWorker(t *testing.T) {
	m := NewManagerWithLocal(0)
	started := make(chan struct{})
	done := make(chan string, 2)
	m.OnFinish = func(j *Job) { done <- j.State }
	j := m.SubmitLocal("install", "cached", "cached", func(ctx context.Context, j *Job) error {
		select {
		case <-started:
			return nil
		default:
			close(started)
			<-ctx.Done()
			return ctx.Err()
		}
	})
	wait := func(want string) {
		t.Helper()
		select {
		case got := <-done:
			if got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal(m.List())
		}
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("local worker did not start")
	}
	m.Cancel(j.ID)
	wait(Canceled)
	if !m.Retry(j.ID) {
		t.Fatal("retry rejected")
	}
	wait(Done)
}
