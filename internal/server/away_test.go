package server

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/deandalianis/papercrane/internal/config"
	"github.com/deandalianis/papercrane/internal/proc"
)

func TestBudgetFollowsWhetherSomebodyIsHere(t *testing.T) {
	t.Setenv("PAPERCRANE_HOME", t.TempDir())
	s, err := New("", "")
	if err != nil {
		t.Fatal(err)
	}
	var here proc.Presence
	s.present = func() proc.Presence { return here }
	s.playing = nil // somebody may be playing on this PC
	want := func(kind string) {
		t.Helper()
		if s.applyCaps(); s.budget.Kind != kind {
			t.Fatalf("got %+v, want %s", s.budget, kind)
		}
	}
	want("normal")
	here.Idle = 11 * time.Minute
	want("away")
	// Sliders and `papercrane budget` change the budget in force.
	w := httptest.NewRecorder()
	s.settings(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"ram_gb": 3, "min_free_ram_gb": 1}`)))
	if c := s.cfg; w.Code != 200 || c.Away.RAMGB != 3 || c.Away.MinFreeRAMGB != 1 || c.RAMGB != s.def.RAMGB || c.MinFreeRAMGB != s.def.MinFreeRAMGB {
		t.Fatalf("%d %s %+v", w.Code, w.Body, c)
	}
	here.Idle = 0
	want("normal")
	here.Locked = true
	want("away")
	s.settings(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(`{"away": {"cpu": 1, "ram_gb": 2, "min_free_ram_gb": 0}, "away_minutes": 0}`)))
	if s.cfg.Away != (config.Amount{CPU: 1, RAMGB: 2}) {
		t.Fatalf("got %+v", s.cfg.Away)
	}
	want("normal")
}

func TestDemandingAppsAreNoticed(t *testing.T) {
	t.Setenv("PAPERCRANE_HOME", t.TempDir())
	s, err := New("", "")
	if err != nil {
		t.Fatal(err)
	}
	here := proc.Presence{Idle: time.Minute}
	s.present = func() proc.Presence { return here }
	s.apps = map[string]string{"valheim": "valheim", "wow": "Wow"}
	s.playing = map[int]string{7: "valheim", 9: "Wow"}
	want := func(kind, name string) {
		t.Helper()
		s.focusEnd = time.Time{} // without the delay after an app closes
		if s.applyCaps(); s.budget.Kind != kind || s.budget.Name != name {
			t.Fatalf("got %+v, want %s %s", s.budget, kind, name)
		}
	}
	want("demanding", "valheim")
	here.Front = 9
	want("demanding", "Wow")
	if !s.budget.Focus || s.budget.CPU != s.cfg.Demanding.CPU {
		t.Errorf("got %+v", s.budget)
	}
	here.Idle = time.Hour // with a game pad
	want("demanding", "Wow")
	here.Front = 1 // left open behind something else
	want("away", "Away")
	here.Idle = 0
	set := func(body string) {
		t.Helper()
		w := httptest.NewRecorder()
		if s.settings(w, httptest.NewRequest("POST", "/", strings.NewReader(body))); w.Code != 200 {
			t.Fatal(w.Body)
		}
	}
	set(`{"not_demanding": "valheim"}`)
	want("demanding", "Wow")
	set(`{"not_demanding": "wow.exe"}`)
	want("normal", "Normal")
	here.Exclusive = true
	want("demanding", "a full-screen app")
	here.Exclusive = false
	set(`{"is_demanding": "valheim"}`)
	want("demanding", "valheim")
	set(`{"detect_demanding": false}`)
	want("normal", "Normal")
	// Something Windows doesn't know.
	set(`{"is_demanding": "render.exe"}`)
	s.playing[11] = "render"
	want("demanding", "render")
	set(`{"not_demanding": "render"}`)
	want("normal", "Normal")
	if c := s.cfg; len(c.DemandingApps) != 0 || len(c.NotDemanding) != 1 {
		t.Errorf("got %v and %v", c.DemandingApps, c.NotDemanding)
	}
	set(`{"normal": {"cpu": 1, "ram_gb": 3, "min_free_ram_gb": 2}, "demanding": {"cpu": 0, "ram_gb": 4, "min_free_ram_gb": 5}}`)
	if c := s.cfg; c.CPU != 1 || c.RAMGB != 3 || c.MinFreeRAMGB != 2 || c.Demanding != (config.Amount{RAMGB: 4, MinFreeRAMGB: 5}) {
		t.Errorf("got %+v", c)
	}
}

func TestWorkflowSettingsAreSaved(t *testing.T) {
	t.Setenv("PAPERCRANE_HOME", t.TempDir())
	s, err := New("", "")
	if err != nil {
		t.Fatal(err)
	}
	set := func(body string) int {
		w := httptest.NewRecorder()
		s.settings(w, httptest.NewRequest("POST", "/api/settings", strings.NewReader(body)))
		return w.Code
	}
	const good = `{"agents": 2, "max_jobs": 3, "workflow": {"easy": {"model": "haiku", "effort": "low"}, "medium": {"model": "sonnet", "effort": "medium"}, "hard": {"model": "fable", "effort": "max"}, "items": 4, "ratings": "lower"}}`
	if code := set(good); code != 200 {
		t.Fatal(code)
	}
	if code := set(`{"workflow": {"easy": {"model": "gpt", "effort": "low"}}}`); code == 200 {
		t.Error("a wrong model was accepted")
	}
	c, err := config.Load(config.Default(64))
	if err != nil || c.Agents != 2 || c.MaxJobs != 3 || c.Workflow.Items != 4 || c.Workflow.Ratings != "lower" || c.Workflow.Hard.Model != "fable" || c.Workflow.Easy.Model != "haiku" {
		t.Errorf("got %+v, %v", c.Workflow, err)
	}
}
