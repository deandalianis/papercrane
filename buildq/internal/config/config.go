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
	"time"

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
	Mode            string       `json:"mode"` // "" is automatic; or "normal", "quiet" or a mode's name
	Modes           []Mode       `json:"modes"`
	Programs        []Program    `json:"programs"`
	Quiet           Program      `json:"quiet"` // used for "quiet" and full-screen games
	FullscreenGames bool         `json:"fullscreen_games"`
	ReuseMinutes    int          `json:"reuse_minutes"` // 0 always runs checks again
	Paused          bool         `json:"paused"`
	AllProjects     bool         `json:"all_projects"`
	Projects        []string     `json:"projects"`
	ExtraSettings   []string     `json:"extra_settings,omitempty"`
	Skip            []string     `json:"skip,omitempty"`
	Rules           []rules.Rule `json:"rules,omitempty"`
}

// Mode is a budget that applies between two times of day.
type Mode struct {
	Name  string  `json:"name"`
	From  string  `json:"from"` // 24-hour "HH:MM"; empty means only by hand
	To    string  `json:"to"`
	CPU   float64 `json:"cpu"`
	RAMGB float64 `json:"ram_gb"`
}

// Program is something that matters more than builds while it runs.
type Program struct {
	Name  string  `json:"name"` // for example "League of Legends.exe"
	CPU   float64 `json:"cpu"`  // cores left for builds; 0 starts no new ones
	RAMGB float64 `json:"ram_gb"`
}

// Default uses three quarters of the cores and half the RAM.
func Default(ramGB float64) Config {
	cores := float64(runtime.NumCPU())
	return Config{
		Modes:    []Mode{{Name: "Night", From: "00:00", To: "08:00", CPU: math.Max(1, cores-2), RAMGB: math.Max(1, math.Floor(ramGB*0.7))}},
		Programs: []Program{}, Quiet: Program{CPU: math.Max(1, math.Floor(cores/6)), RAMGB: math.Max(1, math.Floor(ramGB*0.2))},
		FullscreenGames: true, ReuseMinutes: 120,
		Port: 7717, CPU: math.Max(1, math.Floor(float64(runtime.NumCPU())*0.75)),
		RAMGB: math.Max(1, math.Floor(ramGB*0.5)), MinFreeRAMGB: math.Min(4, math.Floor(ramGB*0.1)),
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
	case c.MaxJobs < 0 || c.RunLimitMinutes < 0 || c.OrphanMinutes < 0 || c.RAMWaitMinutes < 0 || c.ReuseMinutes < 0 || c.KeepLogs < 1 || c.MaxLogMB < 1:
		return errors.New("limits can't be negative, and keep_logs and max_log_mb must be at least 1")
	}
	names := map[string]bool{"": true, "auto": true, "normal": true, "quiet": true}
	for _, m := range c.Modes {
		k := strings.ToLower(m.Name)
		if names[k] {
			return fmt.Errorf("the mode name %q is empty, used twice or reserved", m.Name)
		}
		names[k] = true
		if !(m.CPU >= 1) || !(m.RAMGB >= 1) {
			return fmt.Errorf("mode %s needs at least 1 core and 1 GB", m.Name)
		}
		if _, ok := minutes(m.From); !ok && m.From+m.To != "" {
			return fmt.Errorf("mode %s: times look like 23:30", m.Name)
		}
		if _, ok := minutes(m.To); !ok && m.From+m.To != "" {
			return fmt.Errorf("mode %s: times look like 23:30", m.Name)
		}
	}
	if !names[strings.ToLower(c.Mode)] {
		return fmt.Errorf("there is no mode called %q", c.Mode)
	}
	for _, p := range append([]Program{{"quiet", c.Quiet.CPU, c.Quiet.RAMGB}}, c.Programs...) {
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

func minutes(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	return t.Hour()*60 + t.Minute(), err == nil
}

// Budget is what builds may use right now, and why.
type Budget struct {
	Kind  string  `json:"kind"` // normal, mode, quiet, program or fullscreen
	Name  string  `json:"name"`
	CPU   float64 `json:"cpu"`
	RAMGB float64 `json:"ram_gb"`
	Until string  `json:"until,omitempty"`
	Focus bool    `json:"focus"` // keep builds away from the other cores
	Hold  bool    `json:"hold"`  // start nothing new
}

func (p Program) budget(kind, name string) Budget {
	return Budget{Kind: kind, Name: name, CPU: max(1, p.CPU), RAMGB: p.RAMGB, Focus: true, Hold: p.CPU < 1}
}

// SameProgram compares program names, with or without .exe.
func SameProgram(a, b string) bool {
	cut := func(s string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".exe") }
	return cut(a) == cut(b)
}

// BudgetAt picks the budget. A mode chosen by hand wins, then programs, then
// the time of day.
func (c Config) BudgetAt(now time.Time, running func(string) bool, fullscreen bool) Budget {
	normal := Budget{Kind: "normal", Name: "Normal", CPU: c.CPU, RAMGB: c.RAMGB}
	switch strings.ToLower(c.Mode) {
	case "", "auto":
	case "normal":
		return normal
	case "quiet":
		return c.Quiet.budget("quiet", "Quiet")
	default:
		for _, m := range c.Modes {
			if strings.EqualFold(m.Name, c.Mode) {
				return Budget{Kind: "mode", Name: m.Name, CPU: m.CPU, RAMGB: m.RAMGB}
			}
		}
	}
	var best *Budget
	for _, p := range c.Programs {
		if running(p.Name) {
			if b := p.budget("program", strings.TrimSuffix(p.Name, ".exe")); best == nil || b.Hold || b.CPU < best.CPU && !best.Hold {
				best = &b
			}
		}
	}
	if best != nil {
		return *best
	}
	if fullscreen && c.FullscreenGames {
		return c.Quiet.budget("fullscreen", "a full-screen game")
	}
	at := now.Hour()*60 + now.Minute()
	for _, m := range c.Modes {
		from, ok1 := minutes(m.From)
		to, ok2 := minutes(m.To)
		if ok1 && ok2 && (from < to && at >= from && at < to || from > to && (at >= from || at < to)) {
			return Budget{Kind: "mode", Name: m.Name, CPU: m.CPU, RAMGB: m.RAMGB, Until: m.To}
		}
	}
	return normal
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
	if err := c.Validate(); err != nil {
		return def, fmt.Errorf("config.json: %w", err)
	}
	return c, nil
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
// number. It is empty for anything else.
func Item(p Project) string {
	key := ""
	if b, err := os.ReadFile(filepath.Join(p.Worktree, "AGENTS.md")); err == nil {
		if m := planeProject.FindSubmatch(b); m != nil {
			key = strings.ToUpper(string(m[1]))
		}
	}
	if m := itemBranch.FindStringSubmatch(branch(p.Worktree)); m != nil && (key == "" || strings.EqualFold(m[1], key)) {
		return strings.ToUpper(m[1]) + "-" + m[2]
	}
	if m := itemFolder.FindStringSubmatch(filepath.Base(p.Worktree)); m != nil && !Same(p.Worktree, p.Main) {
		if key == "" {
			return "#" + m[1]
		}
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
