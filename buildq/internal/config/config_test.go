package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWorktreesShareAProject(t *testing.T) {
	base := t.TempDir()
	main, wt := filepath.Join(base, "shop"), filepath.Join(base, "wt", "feature")
	os.MkdirAll(filepath.Join(main, ".git", "worktrees", "feature"), 0o755)
	os.MkdirAll(filepath.Join(wt, "web"), 0o755)
	link := "gitdir: " + filepath.ToSlash(filepath.Join(main, ".git", "worktrees", "feature")) + "\n"
	os.WriteFile(filepath.Join(wt, ".git"), []byte(link), 0o644)
	p := FindProject(filepath.Join(wt, "web"))
	if !Same(p.Main, main) || !Same(p.Worktree, wt) || p.Name != "shop" {
		t.Fatalf("got %+v", p)
	}
	c := Default(32)
	if c.Enabled(p) {
		t.Fatal("a project must be off until it is turned on")
	}
	c.Projects = []string{main}
	if !c.Enabled(p) {
		t.Fatal("turning on the repository must cover its worktrees")
	}
	c.Projects = []string{filepath.Join(base, "sho")}
	if c.Enabled(p) {
		t.Fatal("a partial folder name must not match")
	}
	if got := After(main, `cd "../wt/feature" && cd web &&`); !Same(got, filepath.Join(wt, "web")) {
		t.Fatalf("got %s", got)
	}
}

func TestBrokenConfigKeepsDefaults(t *testing.T) {
	t.Setenv("BUILDQ_HOME", t.TempDir())
	def := Default(32)
	for _, bad := range []string{`{"cpu":0}`, `{"cpu":`, `{"rules":[{"name":"x","match":"(","cpu":1,"ram_gb":1}]}`} {
		os.WriteFile(Path("config.json"), []byte(bad), 0o644)
		c, err := Load(def)
		if err == nil || c.CPU != def.CPU {
			t.Errorf("%s: got cpu %v, err %v", bad, c.CPU, err)
		}
	}
	def.CPU = 5
	if err := Save(def); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(Default(32)); err != nil || c.CPU != 5 {
		t.Fatalf("got %v %v", c.CPU, err)
	}
}

func TestBudgetAt(t *testing.T) {
	c := Default(64)
	c.CPU, c.RAMGB = 12, 32
	c.Modes = []Mode{{"Night", "23:00", "08:00", 22, 44}, {"Lunch", "13:00", "14:00", 20, 40}}
	c.Programs = []Program{{"League of Legends.exe", 4, 12}, {"render.exe", 0, 8}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	at := func(clock string, full bool, programs ...string) Budget {
		now, _ := time.Parse("15:04", clock)
		return c.BudgetAt(now, func(n string) bool {
			for _, p := range programs {
				if SameProgram(p, n) {
					return true
				}
			}
			return false
		}, full)
	}
	for _, x := range []struct {
		b    Budget
		name string
		cpu  float64
	}{
		{at("12:00", false), "Normal", 12}, {at("23:00", false), "Night", 22}, {at("07:59", false), "Night", 22},
		{at("08:00", false), "Normal", 12}, {at("13:30", false), "Lunch", 20},
		{at("02:00", false, "league of legends"), "League of Legends", 4},
		{at("12:00", true), "a full-screen game", c.Quiet.CPU},
	} {
		if x.b.Name != x.name || x.b.CPU != x.cpu {
			t.Errorf("got %+v, want %s %v", x.b, x.name, x.cpu)
		}
	}
	if b := at("12:00", false, "League of Legends.exe", "render.exe"); !b.Hold || b.CPU != 1 || !b.Focus {
		t.Errorf("the strictest program must win, got %+v", b)
	}
	c.Mode = "night"
	if b := at("12:00", false, "render.exe"); b.CPU != 22 {
		t.Errorf("a mode set by hand must win, got %+v", b)
	}
	c.Mode = "nope"
	if c.Validate() == nil {
		t.Error("an unknown mode was accepted")
	}
	c.Mode, c.Modes[0].From = "", "25:00"
	if c.Validate() == nil {
		t.Error("a wrong time was accepted")
	}
}
