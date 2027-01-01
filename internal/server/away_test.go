package server

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/deandalianis/deanery/internal/config"
	"github.com/deandalianis/deanery/internal/proc"
)

func TestBudgetFollowsWhetherSomebodyIsHere(t *testing.T) {
	t.Setenv("DEANERY_HOME", t.TempDir())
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
	// Sliders and `deanery budget` change the budget in force.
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

func TestGamesAreNoticed(t *testing.T) {
	t.Setenv("DEANERY_HOME", t.TempDir())
	s, err := New("", "")
	if err != nil {
		t.Fatal(err)
	}
	here := proc.Presence{Idle: time.Minute}
	s.present = func() proc.Presence { return here }
	s.games = map[string]string{"valheim": "valheim", "wow": "Wow"}
	s.playing = map[int]string{7: "valheim", 9: "Wow"}
	want := func(kind, name string) {
		t.Helper()
		s.focusEnd = time.Time{} // without the delay after a game
		if s.applyCaps(); s.budget.Kind != kind || s.budget.Name != name {
			t.Fatalf("got %+v, want %s %s", s.budget, kind, name)
		}
	}
	want("gaming", "valheim")
	here.Front = 9
	want("gaming", "Wow")
	if !s.budget.Focus || s.budget.CPU != s.cfg.Gaming.CPU {
		t.Errorf("got %+v", s.budget)
	}
	here.Idle = time.Hour // with a game pad
	want("gaming", "Wow")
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
	set(`{"not_game": "valheim"}`)
	want("gaming", "Wow")
	set(`{"not_game": "wow.exe"}`)
	want("normal", "Normal")
	here.Game = true
	want("gaming", "a full-screen game")
	here.Game = false
	set(`{"is_game": "valheim"}`)
	want("gaming", "valheim")
	set(`{"detect_games": false}`)
	want("normal", "Normal")
	// Something Windows doesn't know.
	set(`{"is_game": "render.exe"}`)
	s.playing[11] = "render"
	want("gaming", "render")
	set(`{"not_game": "render"}`)
	want("normal", "Normal")
	if c := s.cfg; len(c.Games) != 0 || len(c.NotGames) != 1 {
		t.Errorf("got %v and %v", c.Games, c.NotGames)
	}
	set(`{"normal": {"cpu": 1, "ram_gb": 3, "min_free_ram_gb": 2}, "gaming": {"cpu": 0, "ram_gb": 4, "min_free_ram_gb": 5}}`)
	if c := s.cfg; c.CPU != 1 || c.RAMGB != 3 || c.MinFreeRAMGB != 2 || c.Gaming != (config.Amount{RAMGB: 4, MinFreeRAMGB: 5}) {
		t.Errorf("got %+v", c)
	}
}
