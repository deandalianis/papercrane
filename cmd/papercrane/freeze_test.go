package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/deandalianis/papercrane/internal/server"
)

// beats tells whether a build with this heartbeat file is at work.
func beats(t *testing.T, file string) bool {
	t.Helper()
	a, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(600 * time.Millisecond)
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(a) != string(b)
}

func frozen(s server.State) bool { return len(s.Active) > 0 && s.Active[0].Frozen }
func thawed(s server.State) bool { return len(s.Active) > 0 && !s.Active[0].Frozen }

func TestPauseStopsRunningBuilds(t *testing.T) {
	e := setup(t, nil)
	heart := filepath.Join(e.dir, "heart")
	c := e.build("", "1", "1", "60", "1", "0", heart) // its child beats
	c.Start()
	e.until("the child", func(server.State) bool { _, err := os.Stat(heart); return err == nil })
	if out := e.must("pause"); !strings.Contains(out, "stop where they are") {
		t.Fatal(out)
	}
	e.until("frozen", frozen)
	if beats(t, heart) {
		t.Fatal("the child goes on during a pause")
	}
	time.Sleep(1500 * time.Millisecond)
	if out := e.must("status"); !strings.Contains(out, " paused ") || !strings.Contains(out, "PAUSED") {
		t.Fatal(out)
	}
	if j := e.state().Active[0]; j.Still < 1.5 || j.Worked() > time.Since(j.Started)-1500*time.Millisecond {
		t.Fatalf("the pause counts as work: %v, still %v", j.Worked(), j.Still)
	}
	// Draining instead wakes it up, and so does a resume.
	if out := e.must("pause", "--drain"); !strings.Contains(out, "finish first") {
		t.Fatal(out)
	}
	e.until("thawed by draining", thawed)
	if !beats(t, heart) {
		t.Fatal("the child didn't go on")
	}
	e.must("pause", "1h", "--drain")
	e.must("pause", "1h")
	e.until("frozen again", frozen)
	e.must("resume")
	e.until("resumed", thawed)
	if !beats(t, heart) {
		t.Fatal("the child didn't go on after the resume")
	}
	// It can be cancelled while it stands still.
	e.must("pause")
	e.until("frozen once more", frozen)
	e.must("cancel", "1")
	e.until("gone", func(s server.State) bool { return len(s.Active) == 0 })
	c.Wait()
	if beats(t, heart) {
		t.Fatal("the child outlived the cancel")
	}
	if h := e.state().History[0]; h.State != server.Cancelled || h.Still < 2 || h.Frozen {
		t.Fatalf("got %+v", h)
	}
}

func TestPausedBuildPasses(t *testing.T) {
	e := setup(t, nil)
	c := e.build("", "1", "1", "3", "1", "0")
	c.Start()
	e.until("running", func(s server.State) bool { return count(s, server.Running) == 1 })
	e.must("pause")
	e.until("frozen", frozen)
	time.Sleep(4 * time.Second)
	if s := e.state(); len(s.Active) != 1 {
		t.Fatal("it ended during the pause")
	}
	e.must("resume")
	if err := c.Wait(); err != nil {
		t.Fatal(err)
	}
	h := e.state().History[0]
	if h.State != server.Passed || h.Still < 4 || h.Worked() > h.Ended.Sub(h.Started)-4*time.Second {
		t.Fatalf("got %+v", h)
	}
}

func TestPauseOneProjectStopsOnlyItsBuilds(t *testing.T) {
	e := setup(t, nil)
	hearts := map[string]string{}
	for _, p := range []string{"one", "two"} {
		os.MkdirAll(filepath.Join(e.dir, p, ".git"), 0o755)
		hearts[p] = filepath.Join(e.dir, p+".heart")
		e.build(p, "1", "1", "60", "1", "0", hearts[p]).Start()
		e.until(p, func(server.State) bool { _, err := os.Stat(hearts[p]); return err == nil })
	}
	e.must("pause", "--project", filepath.Join(e.dir, "one"))
	e.until("one is frozen", func(s server.State) bool { return s.Active[0].Frozen && !s.Active[1].Frozen })
	if beats(t, hearts["one"]) || !beats(t, hearts["two"]) {
		t.Fatal("the wrong one stopped")
	}
	// A new build of the other project starts beside it.
	if b, err := e.build("two", "1", "1", "0.1", "1", "0").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	e.must("resume", "--project", filepath.Join(e.dir, "one"))
	e.until("one goes on", thawed)
}

func TestSomeBuildsFinishDespiteAPause(t *testing.T) {
	e := setup(t, nil)
	c := e.cmd("", "run", "--quiet", "--cpu", "1", "--ram", "1", "--", os.Args[0], "fake", "5", "1", "0")
	c.Start()
	e.until("running", func(s server.State) bool { return count(s, server.Running) == 1 })
	e.must("pause")
	s := e.until("the reason", func(s server.State) bool { return len(s.Active) == 1 && s.Active[0].Why != "" })
	if j := s.Active[0]; j.Frozen || !strings.Contains(j.Why, "finishes before the pause") {
		t.Fatalf("got %+v", j)
	}
	if err := c.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateFinishesPausedBuilds(t *testing.T) {
	e := setup(t, nil)
	e.must("install")
	c := e.build("", "1", "1", "3", "1", "0")
	c.Start()
	e.until("running", func(s server.State) bool { return count(s, server.Running) == 1 })
	e.must("pause")
	e.until("frozen", frozen)
	e.must("install")
	if err := c.Wait(); err != nil {
		t.Fatal("the paused build was lost", err)
	}
	if c := e.state().Config; !c.Paused || !c.Frozen || !c.PausedUntil.IsZero() {
		t.Fatalf("the update changed the pause: %v %v %v", c.Paused, c.Frozen, c.PausedUntil)
	}
}
