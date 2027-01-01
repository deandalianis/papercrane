package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/deandalianis/papercrane/internal/config"
)

func TestChatTitle(t *testing.T) {
	write := func(text string) string {
		p := filepath.Join(t.TempDir(), "chat.jsonl")
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	made, own := `{"type":"ai-title","aiTitle":"Made up"}`+"\n", `{"type":"custom-title","customTitle":"My  own\ttitle"}`+"\n"
	filler := strings.Repeat(`{"type":"user","text":"about a \"custom-title\""}`+"\n", 20000)
	for name, c := range map[string][2]string{
		"own wins":         {own + made, "My own title"},
		"made up":          {made, "Made up"},
		"latest":           {own + `{"type":"custom-title","customTitle":"New"}`, "New"},
		"only at the top":  {own + filler, "My own title"},
		"only at the end":  {filler + made, "Made up"},
		"none":             {filler, ""},
		"half-written end": {own + `{"type":"custom-title","custom`, "My own title"},
	} {
		if got := chatTitle(write(c[0])); got != c[1] {
			t.Errorf("%s: got %q, want %q", name, got, c[1])
		}
	}
	long := chatTitle(write(`{"type":"ai-title","aiTitle":"` + strings.Repeat("é", 300) + `"}`))
	if n := len([]rune(long)); n != 100 {
		t.Error("a long title has", n, "letters")
	}
	if chatTitle("") != "" || chatTitle("chat.jsonl") != "" || chatTitle(filepath.Join(t.TempDir(), "gone.jsonl")) != "" {
		t.Error("made up a title without a transcript")
	}
}

func TestHints(t *testing.T) {
	now := time.Now()
	past := func(command string, took time.Duration, state string) *Job {
		return &Job{Command: command, Main: "p", State: state, Started: now.Add(-took), Ended: now}
	}
	s := &Server{history: []*Job{past("a", time.Minute, Passed), past("a", 4*time.Minute, Passed), past("a", 2*time.Minute, Passed), past("a", time.Hour, Failed), past("b", time.Minute, Passed)}}
	job := func(command string, ran, idle time.Duration) *Job {
		return &Job{Command: command, Main: "p", State: Running, Started: now.Add(-ran), busyAt: now.Add(-idle)}
	}
	for _, c := range []struct {
		j    *Job
		want string
	}{
		{job("a", 7*time.Minute, 0), ""},
		{job("a", 9*time.Minute, 0), "4 min at most"},
		{job("b", time.Hour, 0), ""}, // one earlier run says too little
		{job("b", time.Hour, 4*time.Minute), ""},
		{job("b", time.Hour, 6*time.Minute), "for 6 min"},
		{&Job{Command: "a", Main: "p", State: Queued}, ""},
		{&Job{Command: "g", State: Running, Strata: true, Started: now.Add(-time.Hour), busyAt: now.Add(-20 * time.Minute)}, ""},
		{&Job{Command: "g", State: Running, Strata: true, Started: now.Add(-time.Hour), busyAt: now.Add(-40 * time.Minute)}, "for 40 min"},
		{&Job{Command: "a", Main: "p", State: Running, Slowed: true, Started: now.Add(-time.Hour), busyAt: now}, ""},
		{&Job{Command: "a", Main: "p", State: Running, Slowed: true, Started: now.Add(-time.Hour), busyAt: now.Add(-7 * time.Minute)}, "for 7 min"},
	} {
		got := s.hint(c.j, now)
		if (got == "") != (c.want == "") || !strings.Contains(got, c.want) {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	s.budget.Focus = true
	if got := s.hint(job("b", time.Hour, time.Hour), now); got != "" {
		t.Error("builds step aside for a demanding app, and it says:", got)
	}
}

func TestAPauseEndsByItself(t *testing.T) {
	t.Setenv("PAPERCRANE_HOME", t.TempDir())
	now := time.Now()
	s := &Server{cfg: config.Default(16)}
	s.cfg.Paused, s.cfg.PausedUntil = true, now.Add(time.Minute)
	if s.unpause(now); !s.cfg.Paused {
		t.Fatal("ended too early")
	}
	if s.unpause(now.Add(2 * time.Minute)); s.cfg.Paused || !s.cfg.PausedUntil.IsZero() {
		t.Fatal("still paused")
	}
	if c, err := config.Load(config.Default(16)); err != nil || c.Paused {
		t.Fatal("the file still says paused", err)
	}
	s.cfg.Paused = true // without a time it stays
	if s.unpause(now.Add(1000 * time.Hour)); !s.cfg.Paused {
		t.Fatal("a pause without a time ended")
	}
}
