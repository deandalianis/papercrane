package server

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/deandalianis/deanery/internal/config"
	"github.com/deandalianis/deanery/internal/proc"
	"github.com/deandalianis/deanery/internal/sched"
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
	t.Setenv("DEANERY_HOME", t.TempDir())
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

func TestQuietAndUsualRunsStayApart(t *testing.T) {
	t.Setenv("DEANERY_HOME", t.TempDir())
	s, err := New("", "")
	if err != nil {
		t.Fatal(err)
	}
	r := Submit{Command: "x", Shell: "bash", Cwd: t.TempDir()}
	add := func(quiet bool) (int, bool) {
		r.Quiet = quiet
		id, joined, err := s.Add(r)
		if err != nil {
			t.Fatal(err)
		}
		return id, joined
	}
	a, _ := add(true)
	b, joined := add(false)
	if joined || s.jobs[b].Quiet {
		t.Error("a usual run must not wait with a quiet one")
	}
	if id, joined := add(true); !joined || id != a {
		t.Error("the same quiet run is queued twice")
	}
}

func TestPowerShellScriptsThatNeedTheirFirstLine(t *testing.T) {
	for script, first := range map[string]bool{
		"param($a)\nx": true, "# a note\n\nparam ($a)": true, "<# long\nnote #>\nusing namespace System": true, "[CmdletBinding()] param()": true,
		"npm test": false, "# a note\nnpm test": false, "x; param": false,
	} {
		if (utf8Output(script) == "") != first {
			t.Errorf("%q: got %q", script, utf8Output(script))
		}
	}
}

func TestAnOldConfigIsStoredInTheNewForm(t *testing.T) {
	t.Setenv("DEANERY_HOME", t.TempDir())
	const old = `{"cpu": 3, "ram_gb": 5, "programs": [{"name": "GAME.EXE", "cpu": 1, "ram_gb": 1}]}`
	os.WriteFile(config.Path("config.json"), []byte(old), 0o600)
	if _, err := New("", ""); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(config.Path("config.json"))
	kept, _ := os.ReadFile(config.Path("config-1.4.json"))
	if !strings.Contains(string(b), `"away"`) || !strings.Contains(string(b), "GAME.EXE") || string(kept) != old {
		t.Errorf("got %s and %s", b, kept)
	}
}
