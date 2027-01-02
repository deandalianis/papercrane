package proc

import (
	"testing"
	"time"
)

func TestAway(t *testing.T) {
	const m = time.Minute
	for _, c := range []struct {
		p     Presence
		after time.Duration
		want  bool
	}{
		{Presence{Idle: 9 * m}, 10 * m, false},
		{Presence{Idle: 10 * m}, 10 * m, true},
		{Presence{Locked: true}, 10 * m, true},
		{Presence{Idle: 100 * m, Fullscreen: true}, 10 * m, false}, // a film
		{Presence{Idle: 180 * m, Fullscreen: true}, 10 * m, true},  // left running
		{Presence{Idle: 200 * m, Fullscreen: true}, 240 * m, false},
		{Presence{}, 10 * m, false},                       // unknown
		{Presence{Idle: 100 * m, Locked: true}, 0, false}, // turned off
	} {
		if got := c.p.Away(c.after); got != c.want {
			t.Errorf("%+v after %s: got %v", c.p, c.after, got)
		}
	}
}

func TestGameNames(t *testing.T) {
	got := gameNames([]string{`C:\Riot Games\League of Legends\Game\League of Legends.exe`, `C:\Riot Games\League of Legends\LeagueClientUx.exe`,
		`D:\Games\WoW\Wow.EXE`, `C:\x\Ubisoft Game Launcher\games\GRW.exe`, `C:\x\FooLauncher.exe`, ""})
	if len(got) != 3 || got["league of legends"] != "League of Legends" || got["wow"] != "Wow" || got["grw"] != "GRW" {
		t.Errorf("got %v", got)
	}
}

func TestIsVM(t *testing.T) {
	for name, want := range map[string]bool{"vmmem": true, "vmmemWSL": true, "Vmmem.exe": true, "vmmemory": false, "docker.exe": false} {
		if IsVM(name) != want {
			t.Errorf("%s: want %v", name, want)
		}
	}
}
