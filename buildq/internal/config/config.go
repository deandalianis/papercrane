// Package config holds settings, file locations and project lookup.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/deandalianis/buildq/internal/rules"
)

// Config is the user's config.json.
type Config struct {
	Port            int          `json:"port"`
	CPU             float64      `json:"cpu"`
	RAMGB           float64      `json:"ram_gb"`
	MinFreeRAMGB    float64      `json:"min_free_ram_gb"`
	MaxJobs         int          `json:"max_jobs"`
	HardRAMLimit    bool         `json:"hard_ram_limit"`
	LowPriority     bool         `json:"low_priority"`
	RunLimitMinutes int          `json:"run_limit_minutes"`
	OrphanMinutes   int          `json:"orphan_minutes"`
	RAMWaitMinutes  int          `json:"ram_wait_minutes"`
	KeepLogs        int          `json:"keep_logs"`
	MaxLogMB        int64        `json:"max_log_mb"`
	Mode            string       `json:"mode"` // "auto" or "manual"
	Manual          Amount       `json:"manual"`
	Away            Amount       `json:"away"`         // while nobody uses the PC
	AwayMinutes     int          `json:"away_minutes"` // without input; 0 never counts as away
	Programs        []Program    `json:"programs"`
	Gaming          Amount       `json:"gaming"` // 0 cores starts no new builds
	DetectGames     bool         `json:"detect_games"`
	NotGames        []string     `json:"not_games,omitempty"` // found by mistake
	ReuseMinutes    int          `json:"reuse_minutes"`       // 0 always runs checks again
	Paused          bool         `json:"paused"`
	AllProjects     bool         `json:"all_projects"`
	Projects        []string     `json:"projects"`
	ExtraSettings   []string     `json:"extra_settings,omitempty"`
	Skip            []string     `json:"skip,omitempty"`
	Rules           []rules.Rule `json:"rules,omitempty"`
}

// Amount is what builds may use, and the RAM they must leave free.
type Amount struct {
	CPU          float64 `json:"cpu"`
	RAMGB        float64 `json:"ram_gb"`
	MinFreeRAMGB float64 `json:"min_free_ram_gb"`
}

// Program is something that matters more than builds while it runs.
type Program struct {
	Name  string  `json:"name"` // for example "League of Legends.exe"
	CPU   float64 `json:"cpu"`  // cores left for builds; 0 starts no new ones
	RAMGB float64 `json:"ram_gb"`
}

// Default uses three quarters of the cores and half the RAM, and nearly
// everything while nobody uses the PC.
func Default(ramGB float64) Config {
	cores := float64(runtime.NumCPU())
	free := math.Min(4, math.Floor(ramGB*0.1))
	normal := Amount{math.Max(1, math.Floor(cores*0.75)), math.Max(1, math.Floor(ramGB*0.5)), free}
	return Config{
		Mode: "auto", Manual: normal, AwayMinutes: 10,
		Away:     Amount{math.Max(1, cores-1), math.Max(1, math.Floor(ramGB*0.75)), free},
		Programs: []Program{}, Gaming: Amount{math.Max(1, math.Floor(cores/6)), math.Max(1, math.Floor(ramGB*0.2)), free},
		DetectGames: true, ReuseMinutes: 120,
		Port: 7717, CPU: normal.CPU, RAMGB: normal.RAMGB, MinFreeRAMGB: normal.MinFreeRAMGB,
		LowPriority: true, RunLimitMinutes: 60, OrphanMinutes: 15, RAMWaitMinutes: 10,
		KeepLogs: 200, MaxLogMB: 500, Projects: []string{},
	}
}

// Validate rejects values that would stop the queue from working.
func (c Config) Validate() error {
	switch {
	case c.Port < 1024 || c.Port > 65535:
		return errors.New("port must be between 1024 and 65535")
	case !(c.CPU >= 1) || c.CPU > 4096:
		return errors.New("cpu must be at least 1 core")
	case !(c.RAMGB >= 1) || c.RAMGB > 65536:
		return errors.New("ram_gb must be at least 1")
	case !(c.MinFreeRAMGB >= 0) || c.MinFreeRAMGB > 65536:
		return errors.New("min_free_ram_gb can't be negative")
	case c.MaxJobs < 0 || c.RunLimitMinutes < 0 || c.OrphanMinutes < 0 || c.RAMWaitMinutes < 0 || c.AwayMinutes < 0 || c.ReuseMinutes < 0 || c.KeepLogs < 1 || c.MaxLogMB < 1:
		return errors.New("limits can't be negative, and keep_logs and max_log_mb must be at least 1")
	}
	if c.Mode != "auto" && c.Mode != "manual" {
		return fmt.Errorf("the mode is auto or manual, not %q", c.Mode)
	}
	if !(c.Gaming.MinFreeRAMGB >= 0) || c.Gaming.MinFreeRAMGB > 65536 {
		return errors.New("gaming can't leave less than 0 GB free")
	}
	for name, a := range map[string]Amount{"manual": c.Manual, "away": c.Away} {
		if !(a.CPU >= 1) || a.CPU > 4096 || !(a.RAMGB >= 1) || a.RAMGB > 65536 || !(a.MinFreeRAMGB >= 0) || a.MinFreeRAMGB > 65536 {
			return fmt.Errorf("%s needs at least 1 core and 1 GB, and can't leave less than 0 GB free", name)
		}
	}
	for _, p := range append([]Program{{"gaming", c.Gaming.CPU, c.Gaming.RAMGB}}, c.Programs...) {
		if strings.TrimSpace(p.Name) == "" || strings.ContainsAny(p.Name, `/\\`) {
			return errors.New("a program needs its file name only, such as game.exe")
		}
		if !(p.CPU >= 0) || !(p.RAMGB >= 1) {
			return fmt.Errorf("%s: cores can't be negative, and RAM must be at least 1 GB", p.Name)
		}
	}
	_, err := rules.Compile(c.Rules, c.Skip)
	return err
}

// Budget is what builds may use right now, and why.
type Budget struct {
	Kind string `json:"kind"` // normal, gaming, away, manual or program
	Name string `json:"name"`
	Amount
	Focus bool `json:"focus"` // keep builds away from the other cores
	Hold  bool `json:"hold"`  // start nothing new
}

func (c Config) stepAside(kind, name string, cpu, ram float64) Budget {
	return Budget{Kind: kind, Name: name, Amount: Amount{max(1, cpu), ram, c.Gaming.MinFreeRAMGB}, Focus: true, Hold: cpu < 1}
}

// SameProgram compares program names, with or without .exe.
func SameProgram(a, b string) bool {
	cut := func(s string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".exe") }
	return cut(a) == cut(b)
}

// BudgetNow picks the budget. Manual wins. In auto, programs that come first do,
// then it matters whether somebody uses the PC, and whether for a game.
func (c Config) BudgetNow(running func(string) bool, game string, away bool) Budget {
	if c.Mode == "manual" {
		return Budget{Kind: "manual", Name: "Manual", Amount: c.Manual}
	}
	var best *Budget
	for _, p := range c.Programs {
		if running(p.Name) {
			if b := c.stepAside("program", strings.TrimSuffix(p.Name, ".exe"), p.CPU, p.RAMGB); best == nil || b.Hold || b.CPU < best.CPU && !best.Hold {
				best = &b
			}
		}
	}
	switch {
	case best != nil:
		return *best
	case away:
		return Budget{Kind: "away", Name: "Away", Amount: c.Away}
	case game != "":
		return c.stepAside("gaming", game, c.Gaming.CPU, c.Gaming.RAMGB)
	}
	return Budget{Kind: "normal", Name: "Normal", Amount: Amount{c.CPU, c.RAMGB, c.MinFreeRAMGB}}
}

// Home is where buildq keeps its settings, logs and history.
func Home() string {
	if h := os.Getenv("BUILDQ_HOME"); h != "" {
		return h
	}
	if d := os.Getenv("LOCALAPPDATA"); d != "" {
		return filepath.Join(d, "buildq")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local", "share", "buildq")
}

// Path returns a file inside Home.
func Path(parts ...string) string { return filepath.Join(append([]string{Home()}, parts...)...) }

// Load reads config.json, filling gaps from def. A missing file is not an error.
func Load(def Config) (Config, error) {
	c := def
	b, err := os.ReadFile(Path("config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return def, err
	}
	b = []byte(strings.TrimPrefix(string(b), "\ufeff"))
	if err := json.Unmarshal(b, &c); err != nil {
		return def, fmt.Errorf("config.json: %w", err)
	}
	c.upgrade(b)
	if err := c.Validate(); err != nil {
		return def, fmt.Errorf("config.json: %w", err)
	}
	return c, nil
}

// upgrade turns the modes of version 1.4 and older into the budget for being
// away: the largest of them, which was the one for the night.
func (c *Config) upgrade(file []byte) {
	var old struct {
		Away       *Amount
		Modes      []Amount
		Quiet      *Amount
		Fullscreen *bool `json:"fullscreen_games"`
	}
	if json.Unmarshal(file, &old) != nil || old.Away != nil {
		return
	}
	c.Mode = "auto"
	c.Away.MinFreeRAMGB = min(c.Away.MinFreeRAMGB, c.MinFreeRAMGB)
	c.Manual = Amount{c.CPU, c.RAMGB, c.MinFreeRAMGB}
	if old.Quiet != nil {
		c.Gaming.CPU, c.Gaming.RAMGB = old.Quiet.CPU, old.Quiet.RAMGB
	}
	c.Gaming.MinFreeRAMGB = c.MinFreeRAMGB
	if old.Fullscreen != nil {
		c.DetectGames = *old.Fullscreen
	}
	for i, m := range old.Modes {
		if i == 0 || m.CPU > c.Away.CPU {
			c.Away.CPU, c.Away.RAMGB = m.CPU, m.RAMGB
		}
	}
}

// Save validates and writes config.json.
func Save(c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	return WriteJSON(Path("config.json"), c)
}

// WriteJSON replaces a file in one step, so a crash can't leave half of it.
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(path, append(b, '\n'))
}

// WriteFile writes to a temporary file, then renames it.
func WriteFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// Project identifies a repository and the worktree a command runs in.
type Project struct {
	Name     string `json:"name"`
	Main     string `json:"main"`
	Worktree string `json:"worktree"`
}

// FindProject walks up from dir to the git root. Every worktree of a
// repository gets the same Main folder.
func FindProject(dir string) Project {
	dir = filepath.Clean(dir)
	for d := dir; ; d = filepath.Dir(d) {
		st, err := os.Stat(filepath.Join(d, ".git"))
		if err == nil {
			main := d
			if !st.IsDir() {
				main = mainRepo(d)
			}
			return Project{Name: filepath.Base(main), Main: main, Worktree: d}
		}
		if filepath.Dir(d) == d {
			return Project{Name: filepath.Base(dir), Main: dir, Worktree: dir}
		}
	}
}

func mainRepo(d string) string {
	b, err := os.ReadFile(filepath.Join(d, ".git"))
	if err != nil {
		return d
	}
	g := filepath.ToSlash(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(b)), "gitdir:")))
	if !filepath.IsAbs(filepath.FromSlash(g)) {
		g = filepath.ToSlash(filepath.Join(d, g))
	}
	if i := strings.LastIndex(g, "/worktrees/"); i > 0 {
		root := strings.TrimSuffix(g[:i], "/.git")
		return filepath.FromSlash(root)
	}
	return d // a submodule stands on its own
}

// Same reports whether two paths are equal, ignoring case on Windows.
func Same(a, b string) bool { return key(a) == key(b) }

func key(p string) string {
	p = strings.TrimSuffix(filepath.ToSlash(filepath.Clean(p)), "/")
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}

func inside(parent, child string) bool {
	return key(parent) == key(child) || strings.HasPrefix(key(child), key(parent)+"/")
}

// Enabled reports whether buildq should manage a project. Turning on a folder
// turns on every repository below it.
func (c Config) Enabled(p Project) bool {
	if c.AllProjects {
		return true
	}
	for _, e := range c.Projects {
		if inside(e, p.Main) || inside(e, p.Worktree) {
			return true
		}
	}
	return false
}

type projectFile struct {
	Rules []rules.Rule `json:"rules"`
	Skip  []string     `json:"skip"`
}

// RulesFor merges a repository's .buildq.json with the user's rules.
func (c Config) RulesFor(p Project) (*rules.Set, error) {
	var pf projectFile
	b, err := os.ReadFile(filepath.Join(p.Worktree, ".buildq.json"))
	if err == nil {
		if err := json.Unmarshal([]byte(strings.TrimPrefix(string(b), "\ufeff")), &pf); err != nil {
			return nil, fmt.Errorf(".buildq.json: %w", err)
		}
	}
	set, err := rules.Compile(append(pf.Rules, c.Rules...), append(pf.Skip, c.Skip...))
	if err != nil {
		return nil, err
	}
	for _, f := range []string{"AGENTS.md", "CLAUDE.md"} {
		b, err := os.ReadFile(filepath.Join(p.Worktree, f))
		if err != nil {
			continue
		}
		if m := testCommand.FindSubmatch(b); m != nil {
			return set, set.AddTestCommand(string(m[1]))
		}
	}
	return set, nil
}

var (
	planeProject = regexp.MustCompile("(?m)^\\s*[-*+]\\s+[*_]*Plane project[*_]*:[*_]*\\s*[*_`]*([A-Za-z0-9]+)")
	itemBranch   = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]*)-(\d+)-.`)
	itemFolder   = regexp.MustCompile(`-(\d+)$`)
)

// Item names the work item a worktree is for, such as ESHOP-14: from a branch
// named <key>-<number>-<name>, or else from a worktree folder that ends in the
// number. The key is the "Plane project" in AGENTS.md; without one there are no
// items.
func Item(p Project) string {
	b, _ := os.ReadFile(filepath.Join(p.Worktree, "AGENTS.md"))
	m := planeProject.FindSubmatch(b)
	if m == nil {
		return ""
	}
	key := strings.ToUpper(string(m[1]))
	if m := itemBranch.FindStringSubmatch(branch(p.Worktree)); m != nil && strings.EqualFold(m[1], key) {
		return key + "-" + m[2]
	}
	if m := itemFolder.FindStringSubmatch(filepath.Base(p.Worktree)); m != nil && !Same(p.Worktree, p.Main) {
		return key + "-" + m[1]
	}
	return ""
}

// branch reads the branch a worktree is on, or nothing between branches.
func branch(worktree string) string {
	git := filepath.Join(worktree, ".git")
	if b, err := os.ReadFile(git); err == nil {
		git = filepath.FromSlash(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(b)), "gitdir:")))
		if !filepath.IsAbs(git) {
			git = filepath.Join(worktree, git)
		}
	}
	b, _ := os.ReadFile(filepath.Join(git, "HEAD"))
	name, _ := strings.CutPrefix(strings.TrimSpace(string(b)), "ref: refs/heads/")
	return name
}

// The line that dean-agent-workflow keeps under "Workflow settings".
var testCommand = regexp.MustCompile("(?m)^\\s*[-*]\\s*Test command:\\s*`([^`\\n]+)`")

var drive = regexp.MustCompile(`^/(?:mnt/)?([a-zA-Z])(/|$)`)
var cdArg = regexp.MustCompile(`(?i)(?:^|[;&\n]\s*)(?:cd|pushd|set-location|sl|chdir)\s+(?:/d\s+)?(?:"([^"]*)"|'([^']*)'|([^\s;&]+))`)

// After follows the cd commands in a prefix, starting from dir.
func After(dir, prefix string) string {
	for _, m := range cdArg.FindAllStringSubmatch(prefix, -1) {
		t := m[1] + m[2] + m[3]
		if runtime.GOOS == "windows" {
			t = drive.ReplaceAllString(t, "$1:/")
		}
		if t == "" || strings.ContainsAny(t, "$~`%") {
			continue
		}
		if t = filepath.FromSlash(t); filepath.IsAbs(t) {
			dir = t
		} else {
			dir = filepath.Join(dir, t)
		}
	}
	return dir
}
