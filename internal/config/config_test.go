package config

import (
	"os"
	"path/filepath"
	"testing"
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
	t.Setenv("DEANERY_HOME", t.TempDir())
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

func TestBudgetNow(t *testing.T) {
	c := Default(64)
	c.CPU, c.RAMGB, c.MinFreeRAMGB = 12, 32, 10
	c.Away, c.Manual, c.Gaming = Amount{22, 44, 4}, Amount{6, 20, 8}, Amount{5, 10, 12}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		b         Budget
		name      string
		cpu, free float64
	}{
		{c.BudgetNow("", false), "Normal", 12, 10}, {c.BudgetNow("", true), "Away", 22, 4},
		{c.BudgetNow("valheim", false), "valheim", 5, 12}, {c.BudgetNow("valheim", true), "Away", 22, 4},
	} {
		if x.b.Name != x.name || x.b.CPU != x.cpu || x.b.MinFreeRAMGB != x.free || x.b.Focus != (x.name == "valheim") {
			t.Errorf("got %+v, want %s %v %v", x.b, x.name, x.cpu, x.free)
		}
	}
	c.Gaming.CPU = 0
	if b := c.BudgetNow("valheim", false); !b.Hold || b.CPU != 1 {
		t.Errorf("0 cores must start nothing new, got %+v", b)
	}
	c.Mode = "manual"
	if b := c.BudgetNow("valheim", true); b.Amount != c.Manual || b.Focus || b.Hold {
		t.Errorf("manual must win, got %+v", b)
	}
	c.Games, c.NotGames = []string{"render.exe"}, []string{"Editor"}
	if !c.IsGame("render") || !c.IsGame("valheim") || c.IsGame("editor.exe") {
		t.Error("the lists of games don't count")
	}
	if c.DetectGames = false; !c.IsGame("Render.exe") || c.IsGame("valheim") {
		t.Error("only the listed game must count")
	}
	c.Mode = "night"
	if c.Validate() == nil {
		t.Error("an unknown mode was accepted")
	}
	c.Mode, c.Away.CPU = "auto", 0
	if c.Validate() == nil {
		t.Error("no cores while away were accepted")
	}
}

func TestOldModesBecomeTheBudgetForBeingAway(t *testing.T) {
	t.Setenv("DEANERY_HOME", t.TempDir())
	load := func(text string) Config {
		t.Helper()
		if err := os.WriteFile(Path("config.json"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Load(Default(64))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := load(`{"cpu": 18, "ram_gb": 22, "min_free_ram_gb": 10, "mode": "night", "fullscreen_games": false, "programs": [{"name": "League of Legends.exe", "cpu": 4, "ram_gb": 12}], "quiet": {"name": "", "cpu": 3, "ram_gb": 9}, "modes": [
		{"name": "Lunch", "from": "", "to": "", "cpu": 20, "ram_gb": 30}, {"name": "Night", "from": "00:00", "to": "08:00", "cpu": 23, "ram_gb": 45}]}`)
	if c.Mode != "auto" || c.Away != (Amount{23, 45, 4}) || c.Manual != (Amount{18, 22, 10}) || c.Gaming != (Amount{3, 9, 10}) || c.DetectGames || len(c.Games) != 1 || c.Games[0] != "League of Legends.exe" || c.AwayMinutes != 10 {
		t.Errorf("got %+v", c)
	}
	// Once saved, it isn't an old file any more.
	c.Mode, c.Away.CPU = "manual", 9
	if err := Save(c); err != nil {
		t.Fatal(err)
	}
	if again, err := Load(Default(64)); err != nil || again.Mode != "manual" || again.Away.CPU != 9 {
		t.Errorf("got %+v %v", again, err)
	}
	if c := load(`{"cpu": 5, "ram_gb": 20, "mode": "manual", "manual": {"cpu": 2, "ram_gb": 3}, "detect_games": true, "fullscreen_games": false, "quiet": {"cpu": 4}}`); c.Mode != "manual" || c.Manual.CPU != 2 || !c.DetectGames || c.Gaming.CPU != 4 || c.Gaming.RAMGB != Default(64).Gaming.RAMGB {
		t.Errorf("what the file says in the new way must stay, got %+v", c)
	}
	if c := load(`{"cpu": 5, "modes": []}`); c.Mode != "auto" || c.Away != Default(64).Away || c.Manual.CPU != 5 {
		t.Errorf("got %+v", c)
	}
}

func TestItemFromBranchOrFolder(t *testing.T) {
	base := t.TempDir()
	main := filepath.Join(base, "shop")
	link := func(folder, head, agents string) Project {
		wt, git := filepath.Join(base, folder), filepath.Join(main, ".git", "worktrees", folder)
		os.MkdirAll(wt, 0o755)
		os.MkdirAll(git, 0o755)
		os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+filepath.ToSlash(git)+"\n"), 0o644)
		os.WriteFile(filepath.Join(git, "HEAD"), []byte(head+"\n"), 0o644)
		os.WriteFile(filepath.Join(wt, "AGENTS.md"), []byte(agents), 0o644)
		return FindProject(wt)
	}
	const key = "\ufeff## Workflow settings\r\n\r\n- Owner: Dean\r\n- **Plane project:** `ESHOP` (main)\r\n"
	for _, c := range []struct{ folder, head, agents, want string }{
		{"shop-14", "ref: refs/heads/eshop-14-add-cart", key, "ESHOP-14"},
		{"other", "ref: refs/heads/eshop-15-add-cart", key, "ESHOP-15"},
		{"shop-20", "ref: refs/heads/eshop-20-add-cart", "no settings here", ""},
		{"shop-16", "0123456789012345678901234567890123456789", key, "ESHOP-16"}, // while rebasing
		{"shop-17", "ref: refs/heads/fix-404-page", key, "ESHOP-17"},
		{"shop-18", "ref: refs/heads/develop", key, "ESHOP-18"},
		{"shop-train", "ref: refs/heads/merge-train", key, ""},
		{"spare", "ref: refs/heads/release-2026", key, ""},
	} {
		if got := Item(link(c.folder, c.head, c.agents)); got != c.want {
			t.Errorf("%s on %s: got %q, want %q", c.folder, c.head, got, c.want)
		}
	}
	// The repository folder itself is not an item, whatever it is called.
	repo := filepath.Join(base, "area-51")
	os.MkdirAll(filepath.Join(repo, ".git"), 0o755)
	os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	if got := Item(FindProject(repo)); got != "" {
		t.Errorf("got %q", got)
	}
	if got := Item(FindProject(t.TempDir())); got != "" {
		t.Errorf("a folder without git: got %q", got)
	}
}
