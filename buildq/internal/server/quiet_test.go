package server

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/deandalianis/buildq/internal/proc"
	"github.com/deandalianis/buildq/internal/sched"
)

func TestVerdictOnAQuietRun(t *testing.T) {
	n := time.Duration(runtime.NumCPU())
	at := time.Now()
	// The PC was busy for this part of the time, and the job for that.
	run := func(busy, own float64, long time.Duration) (point, hearing) {
		end := point{at.Add(long), proc.System{Busy: uint64(busy * 1e6), Total: 1e6}, time.Duration(own * float64(long*n))}
		return end, hearing{start: point{at: at}, mark: point{at: at}, gpu: -1}
	}
	for _, x := range []struct {
		busy, own float64
		long      time.Duration
		gpu       int
		here      bool
		slowed    bool
		bad       bool
		want, not string
	}{
		{0.53, 0.5, time.Minute, 5, false, false, false, "used 3% of the PC", "graphics"},
		{0.72, 0.5, time.Minute, 57, false, false, true, "57% busy", "Somebody"},
		{0.5, 0.5, time.Minute, -1, true, false, false, "Somebody", "again"},
		{0.5, 0.5, time.Minute, -1, true, true, true, "game", "Somebody"},
		{0.9, 0.1, time.Second, -1, false, false, false, "too briefly", "again"},
	} {
		end, h := run(x.busy, x.own, x.long)
		h.gpu, h.here = x.gpu, x.here
		text, bad := h.verdict(end, x.slowed)
		if bad != x.bad || !strings.Contains(text, x.want) || strings.Contains(text, x.not) {
			t.Errorf("%+v: got %v %q", x, bad, text)
		}
	}
}

func TestQuietRunsTakeTurnsWithTheOthers(t *testing.T) {
	t.Setenv("BUILDQ_HOME", t.TempDir())
	s, err := New("", "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	reason := func() string {
		var l sched.Limits
		s.quietLimits(&l, now)
		return l.Quiet
	}
	if runtime.GOOS == "windows" {
		if !strings.Contains(reason(), "away") {
			t.Errorf("somebody is here, got %q", reason())
		}
	}
	s.away = true
	if reason() != "" {
		t.Errorf("nobody is here, got %q", reason())
	}
	s.quiet.from = now.Add(-20 * time.Minute)
	s.quietEnd(&Job{Ended: now})
	s.jobs[1] = &Job{ID: 1, State: Queued}
	if reason() != "" {
		t.Errorf("the turn isn't over, got %q", reason())
	}
	s.quiet.from = now.Add(-31 * time.Minute)
	s.quietEnd(&Job{Ended: now})
	if !strings.Contains(reason(), "turn until") {
		t.Errorf("the others must get a turn, got %q", reason())
	}
	delete(s.jobs, 1)
	if reason() != "" {
		t.Errorf("nothing else waits, got %q", reason())
	}
}
