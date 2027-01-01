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
	t.Setenv("PAPERCRANE_HOME", t.TempDir())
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
	c.Away, c.Manual, c.Demanding = Amount{22, 44, 4}, Amount{6, 20, 8}, Amount{5, 10, 12}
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
	c.Demanding.CPU = 0
	if b := c.BudgetNow("valheim", false); !b.Hold || b.CPU != 1 {
		t.Errorf("0 cores must start nothing new, got %+v", b)
	}
	c.Mode = "manual"
	if b := c.BudgetNow("valheim", true); b.Amount != c.Manual || b.Focus || b.Hold {
		t.Errorf("manual must win, got %+v", b)
	}
	c.DemandingApps, c.NotDemanding = []string{"render.exe"}, []string{"Editor"}
	if !c.IsDemanding("render") || !c.IsDemanding("valheim") || c.IsDemanding("editor.exe") {
		t.Error("the lists of apps don't count")
	}
	if c.DetectDemanding = false; !c.IsDemanding("Render.exe") || c.IsDemanding("valheim") {
		t.Error("only the listed app must count")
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
	const key = "\ufeff## Workflow settings\r\n\r\n- Owner: Sam\r\n- **Plane project:** `SHOP` (main)\r\n"
	for _, c := range []struct{ folder, head, agents, want string }{
		{"shop-14", "ref: refs/heads/shop-14-add-cart", key, "SHOP-14"},
		{"other", "ref: refs/heads/shop-15-add-cart", key, "SHOP-15"},
		{"shop-20", "ref: refs/heads/shop-20-add-cart", "no settings here", ""},
		{"shop-16", "0123456789012345678901234567890123456789", key, "SHOP-16"}, // while rebasing
		{"shop-17", "ref: refs/heads/fix-404-page", key, "SHOP-17"},
		{"shop-18", "ref: refs/heads/develop", key, "SHOP-18"},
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

func TestWorkflowChoices(t *testing.T) {
	t.Setenv("PAPERCRANE_HOME", t.TempDir())
	def := Default(64)
	os.WriteFile(Path("config.json"), []byte(`{"workflow": {"hard": {"effort": "max"}, "items": 3}}`), 0o600)
	c, err := Load(def)
	if err != nil || c.Workflow.Easy != def.Workflow.Easy || c.Workflow.Hard != (Level{"opus", "max"}) || c.Workflow.Items != 3 {
		t.Fatalf("got %+v, %v", c.Workflow, err)
	}
	for _, edit := range []func(*Workflow){
		func(w *Workflow) { w.Easy.Model = "gpt" },
		func(w *Workflow) { w.Hard.Effort = "" },
		func(w *Workflow) { w.Items = -1 },
		func(w *Workflow) { w.Ratings = "maybe" },
	} {
		b := def
		if edit(&b.Workflow); b.Validate() == nil {
			t.Errorf("accepted %+v", b.Workflow)
		}
	}
}
