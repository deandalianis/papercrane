// Package server is the background service that owns the queue.
package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/deandalianis/papercrane/internal/config"
	"github.com/deandalianis/papercrane/internal/proc"
	"github.com/deandalianis/papercrane/internal/sched"
	"github.com/deandalianis/papercrane/internal/snap"
)

// Job states.
const (
	Queued    = "queued"
	Running   = "running"
	Passed    = "passed"
	Failed    = "failed"
	Cancelled = "cancelled"
	Lost      = "lost"
)

// Submit is a request to run a command.
type Submit struct {
	Command   string            `json:"command"`
	Shell     string            `json:"shell"` // bash, powershell or argv
	ShellPath string            `json:"shell_path"`
	Argv      []string          `json:"argv,omitempty"`
	Cwd       string            `json:"cwd"`
	Env       []string          `json:"env"`
	RuleEnv   map[string]string `json:"rule_env,omitempty"`
	Rule      string            `json:"rule"`
	CPU       float64           `json:"cpu"`
	RAMGB     float64           `json:"ram_gb"`
	Limit     int               `json:"limit_minutes,omitempty"`
	First     bool              `json:"first,omitempty"`
	Quiet     bool              `json:"quiet,omitempty"` // it measures performance
	Session   string            `json:"session,omitempty"`
	Agent     string            `json:"agent,omitempty"`
	Chat      string            `json:"chat,omitempty"` // the transcript of the chat
	ShareKey  string            `json:"share_key,omitempty"`
	ReuseKey  string            `json:"reuse_key,omitempty"` // everything but the code; empty if a pass can't be reused
	CheckKey  string            `json:"check_key,omitempty"` // names a check to watch for flakiness, without the code
	Title     string            `json:"title,omitempty"`     // what it runs, in a few words
	Taps      []int             `json:"taps,omitempty"`      // places in Command, after a pipe, to copy the output
	Piped     bool              `json:"piped,omitempty"`     // Command ends with a build piped into filters
	Early     bool              `json:"early,omitempty"`     // the same, but a filter may cut the build off
	Strata    bool              `json:"strata,omitempty"`    // it is an agent that runs on Strata
	Parent    int               `json:"parent,omitempty"`    // the job of the agent that asked for it
}

// Job is one queued command. Its exported fields are safe to store and show.
type Job struct {
	ID        int       `json:"id"`
	Command   string    `json:"command"`
	Title     string    `json:"title,omitempty"` // what it builds or tests, in a few words
	Item      string    `json:"item,omitempty"`  // the work item it is for, such as SHOP-14
	Rule      string    `json:"rule"`
	Project   string    `json:"project"`
	Main      string    `json:"main"`
	Dir       string    `json:"dir"`
	Cwd       string    `json:"cwd"`
	Session   string    `json:"session,omitempty"`
	Agent     string    `json:"agent,omitempty"`
	Chat      string    `json:"chat,omitempty"` // the title of the chat that started it
	State     string    `json:"state"`
	Exit      int       `json:"exit"`
	Note      string    `json:"note,omitempty"`
	CPU       float64   `json:"cpu"`
	RAMGB     float64   `json:"ram_gb"`
	Measured  bool      `json:"measured"`
	Queued    time.Time `json:"queued"`
	Started   time.Time `json:"started,omitzero"`
	Ended     time.Time `json:"ended,omitzero"`
	NowRAMGB  float64   `json:"now_ram_gb"`
	NowCPU    float64   `json:"now_cpu"`
	PeakGB    float64   `json:"peak_gb"`
	AvgCPU    float64   `json:"avg_cpu"`
	Held      bool      `json:"held"`
	Parked    bool      `json:"parked,omitempty"` // its project is paused
	Priority  int       `json:"priority"`
	Why       string    `json:"why,omitempty"`
	Place     int       `json:"place,omitempty"`     // in the order jobs are considered, from 1
	StartsIn  int       `json:"starts_in,omitempty"` // rough seconds, 0 if nobody can tell
	EndsIn    int       `json:"ends_in,omitempty"`   // the same for a running job
	Waiters   int       `json:"waiters"`
	Frozen    bool      `json:"frozen,omitempty"` // it stands still while the queue or its project is paused
	Still     float64   `json:"still,omitempty"`  // seconds it stood still so far
	Hint      string    `json:"hint,omitempty"`   // what is odd about it while it runs
	Docker    bool      `json:"docker,omitempty"`
	Quiet     bool      `json:"quiet,omitempty"`     // it measures performance and runs alone
	Noise     string    `json:"noise,omitempty"`     // how quiet the PC was during it
	Disturbed bool      `json:"disturbed,omitempty"` // and that it was too loud
	Slowed    bool      `json:"slowed,omitempty"`    // ran while builds were kept quiet
	Hidden    int       `json:"hidden,omitempty"`    // the build's own exit code, when a pipe turned it into 0
	Filtered  bool      `json:"filtered,omitempty"`  // the build passed, and a filter after it returned the exit code
	Suspect   bool      `json:"suspect,omitempty"`   // it returned 0, but output that a pipe cut off names failed tests
	Shell     string    `json:"shell,omitempty"`
	Strata    bool      `json:"strata,omitempty"` // an agent that runs on Strata
	Parent    int       `json:"parent,omitempty"` // the running agent that waits for it

	Tests    []string `json:"tests,omitempty"`     // that failed here, or that FlakyJob had
	FlakyJob int      `json:"flaky_job,omitempty"` // it failed on the same code, and this one passed

	req        Submit
	group      *proc.Group
	lastSeen   time.Time
	cancelled  string
	heard      hearing
	stillFrom  time.Time // since when it stands still
	noFreeze   bool      // that failed, so it runs to its end
	cpuTime    time.Duration
	sampled    time.Time
	busyAt     time.Time // when it last used CPU or printed something
	logged     int64
	recent     recent
	squeezed   time.Duration // time in which it may have got less CPU than it asked for
	slow       time.Duration // time spent in quiet mode
	vmRAM      uint64        // Docker's machine before this job
	vmRate     float64
	vmCPU      time.Duration
	vmNow      float64 // GB and cores in use through Docker
	vmPeak     float64
	vmCores    float64
	vmShared   bool // other Docker jobs ran too, so the numbers are a split
	statusFile string
}

// ran is how long the job had worked at a moment, without the time it stood still.
func (j *Job) ran(at time.Time) time.Duration {
	d := at.Sub(j.Started) - time.Duration(j.Still*float64(time.Second))
	if j.Frozen {
		d -= at.Sub(j.stillFrom)
	}
	return max(0, d)
}

// Name says in a few words what the job is.
func (j *Job) Name() string {
	name := j.Title
	if name == "" {
		name = strings.Join(strings.Fields(j.Command), " ")
	}
	if j.Item != "" {
		return j.Item + ": " + name
	}
	return name
}

func (j *Job) done() bool { return j.State != Queued && j.State != Running }

const restarting = "papercrane is restarting"

const projectPaused = "this project is paused"

type cost struct {
	CPU float64 `json:"cpu"`
	RAM float64 `json:"ram_gb"`
}

// Server owns all jobs.
type Server struct {
	mu       sync.Mutex
	cfg      config.Config
	cfgTime  time.Time
	cfgError string
	def      config.Config
	root     *proc.Root
	exe      string
	token    string
	session  string
	codes    map[string]time.Time
	jobs     map[int]*Job
	history  []*Job
	leaving  []*Job // waiting jobs that the next service takes over
	week     []ran
	nextID   int
	last     map[string]time.Time
	learned  map[string][]cost
	sys      proc.System
	busy     float64
	pc       recent // the same, evened out
	wake     chan struct{}
	stop     chan struct{}
	stopOnce sync.Once
	warning  string
	budget   config.Budget
	present  func() proc.Presence
	away     bool
	quiet    quiet
	known    func() map[string]string
	apps     map[string]string // the demanding apps Windows knows, by lower-case name
	appsAt   time.Time
	playing  map[int]string // the running ones, by process
	focusEnd time.Time
	vm       proc.Process
	vmRate   float64 // cores
	vmAt     time.Time
	passes   map[string]pass
	saved    savings
	fails    map[string]failure // by check and code
	flaky    []Flaky            // newest first
}

// pass is a check that succeeded on a known state of the code.
type pass struct {
	Job  int           `json:"job"`
	At   time.Time     `json:"at"`
	Took time.Duration `json:"took"`
	// The check and the code it ran on, so that a later failure can undo it.
	Check string `json:"check,omitempty"`
	Tree  string `json:"tree,omitempty"`
}

type savings struct {
	Count int           `json:"count"`
	Time  time.Duration `json:"time"`
}

// New prepares a service using the files in config.Home.
func New(exe, token string) (*Server, error) {
	// It outlives a restart, so that an open page carries on.
	session, err := secret("session")
	if err != nil {
		return nil, err
	}
	sys := proc.ReadSystem()
	s := &Server{
		def: config.Default(float64(sys.TotalRAM) / proc.GB), exe: exe, token: token, session: session,
		codes: map[string]time.Time{}, jobs: map[int]*Job{}, nextID: 1, last: map[string]time.Time{},
		learned: map[string][]cost{}, sys: sys, present: proc.Present, known: proc.Games, wake: make(chan struct{}, 1), stop: make(chan struct{}),
		passes: map[string]pass{}, fails: map[string]failure{},
	}
	for _, d := range []string{"logs", "tmp", "tickets"} {
		if err := os.MkdirAll(config.Path(d), 0o700); err != nil {
			return nil, err
		}
	}
	s.cfg = s.def
	s.reload(true)
	if _, err := os.Stat(config.Path("config.json")); errors.Is(err, os.ErrNotExist) {
		if err := s.save(); err != nil {
			return nil, err
		}
	}
	root, err := proc.NewRoot()
	if err != nil {
		return nil, err
	}
	s.root = root
	s.look()
	s.applyCaps()
	s.loadHistory()
	return s, nil
}

// look notes which demanding apps run and how much Docker's machine uses.
func (s *Server) look() {
	now := time.Now()
	list := proc.Processes()
	if list == nil {
		return
	}
	if now.Sub(s.appsAt) > time.Minute {
		s.apps, s.appsAt = s.known(), now
	}
	s.playing = map[int]string{}
	apps := maps.Clone(s.apps)
	if apps == nil {
		apps = map[string]string{}
	}
	for _, g := range s.cfg.DemandingApps {
		g = strings.TrimSpace(g)
		if strings.HasSuffix(strings.ToLower(g), ".exe") {
			g = g[:len(g)-4]
		}
		apps[strings.ToLower(g)] = g
	}
	vm := proc.Process{}
	for _, p := range list {
		name := strings.TrimSuffix(strings.ToLower(p.Name), ".exe")
		if g, ok := apps[name]; ok {
			s.playing[p.PID] = g
		}
		if proc.IsVM(p.Name) {
			vm.PID, vm.RAM, vm.CPU = vm.PID+p.PID, vm.RAM+p.RAM, vm.CPU+p.CPU
		}
	}
	d := now.Sub(s.vmAt)
	s.vmRate = 0
	if vm.PID != 0 && vm.PID == s.vm.PID && d > 0 {
		s.vmRate = max(0, float64(vm.CPU-s.vm.CPU)/float64(d))
	}
	s.vm, s.vmAt = vm, now
}

// demanding names the demanding app that is running, or nothing. One in front of the others
// counts as covering the screen: some input devices, such as game pads, aren't noticed.
func (s *Server) demanding(here *proc.Presence) string {
	name := ""
	for pid, g := range s.playing {
		if !s.cfg.IsDemanding(g) {
			continue
		}
		if pid == here.Front {
			here.Fullscreen = true
			return g
		}
		name = max(name, g) // always the same one of several
	}
	if name == "" && here.Exclusive && s.cfg.DetectDemanding {
		return "a full-screen app"
	}
	return name
}

// choose works out the budget. Stepping aside starts at once, but ends only after the
// app has been gone for a while, so a restart doesn't cause a burst.
func (s *Server) choose() (changed bool) {
	now := time.Now()
	here := s.present()
	app := s.demanding(&here)
	s.away = here.Away(time.Duration(s.cfg.AwayMinutes) * time.Minute)
	b := s.cfg.BudgetNow(app, s.away)
	if b.Kind == "demanding" {
		s.focusEnd = now.Add(30 * time.Second)
	} else if b.Kind == "normal" && s.budget.Kind == "demanding" && now.Before(s.focusEnd) && s.cfg.IsDemanding(s.budget.Name) {
		return false
	}
	changed = b != s.budget
	s.budget = b
	return changed
}

func (s *Server) applyCaps() {
	s.choose()
	s.setCaps()
}

func (s *Server) setCaps() {
	c := proc.Caps{Cores: min(s.budget.CPU, float64(runtime.NumCPU())), LowPriority: s.cfg.LowPriority, Focus: s.budget.Focus}
	if s.quietRuns() && !s.budget.Focus {
		c.Cores, c.LowPriority = float64(runtime.NumCPU()), s.cfg.LowPriority && !s.away
	}
	if s.cfg.HardRAMLimit {
		// Never below the normal budget: a demanding app must not make builds crash.
		c.RAMBytes = uint64(max(s.cfg.RAMGB, s.budget.RAMGB) * proc.GB)
	}
	s.warning = ""
	if err := s.root.SetCaps(c); err != nil {
		s.warning = "The CPU cap couldn't be applied: " + err.Error()
	}
}

// reload picks up edits to config.json. A broken file keeps the last good one.
func (s *Server) reload(force bool) {
	st, err := os.Stat(config.Path("config.json"))
	if err != nil || (!force && st.ModTime().Equal(s.cfgTime)) {
		return
	}
	s.cfgTime = st.ModTime()
	c, err := config.Load(s.def)
	if err != nil {
		s.cfgError = err.Error()
		return
	}
	s.cfg, s.cfgError = c, ""
	if s.root != nil {
		s.applyCaps()
	}
}

func (s *Server) save() error {
	if err := config.Save(s.cfg); err != nil {
		return err
	}
	if st, err := os.Stat(config.Path("config.json")); err == nil {
		s.cfgTime = st.ModTime()
	}
	s.cfgError = ""
	return nil
}

func (s *Server) loadHistory() {
	readJSON("learned.json", &s.learned)
	readJSON("passes.json", &s.passes)
	readJSON("saved.json", &s.saved)
	readJSON("fails.json", &s.fails)
	readJSON("flaky.json", &s.flaky)
	if f, err := os.Open(config.Path("history.jsonl")); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 1<<22)
		for sc.Scan() {
			j := &Job{}
			if json.Unmarshal(sc.Bytes(), j) == nil && j.ID > 0 {
				s.history = append(s.history, j)
				s.nextID = max(s.nextID, j.ID+1)
			}
		}
		f.Close()
	}
	s.trim()
	s.loadWeek()
	// Jobs that were active when the service died are gone.
	var active []*Job
	readJSON("active.json", &active)
	known := map[int]bool{}
	for _, j := range append(slices.Clone(s.history), active...) {
		known[j.ID] = true
	}
	s.takeBack(known)
	for _, j := range active {
		s.nextID = max(s.nextID, j.ID+1)
		j.State, j.Exit, j.Ended, j.Waiters, j.Why, j.Place = Lost, 75, time.Now(), 0, "", 0
		j.Note = "papercrane stopped before this job finished"
		s.record(j)
	}
	s.saveActive()
	Forget()
	old, _ := os.ReadDir(config.Path("tmp"))
	for _, e := range old {
		os.Remove(config.Path("tmp", e.Name()))
	}
}

func readJSON(name string, v any) {
	if b, err := os.ReadFile(config.Path(name)); err == nil {
		json.Unmarshal(b, v)
	}
}

func (s *Server) record(j *Job) {
	if r, ok := ranOf(j); ok {
		s.remember(r)
	}
	s.history = append(s.history, j)
	if f, err := os.OpenFile(config.Path("history.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		json.NewEncoder(f).Encode(j)
		f.Close()
	}
	s.trim()
}

// trim drops old history and logs, rewriting the file only now and then.
func (s *Server) trim() {
	keep := s.cfg.KeepLogs
	if len(s.history) < keep+keep/4+10 {
		return
	}
	for _, j := range s.history[:len(s.history)-keep] {
		removeLogs(j.ID)
	}
	s.history = append([]*Job(nil), s.history[len(s.history)-keep:]...)
	var b strings.Builder
	enc := json.NewEncoder(&b)
	for _, j := range s.history {
		enc.Encode(j)
	}
	config.WriteFile(config.Path("history.jsonl"), []byte(b.String()))
}

func (s *Server) saveActive() {
	list := s.sorted()
	config.WriteJSON(config.Path("active.json"), list)
}

func (s *Server) sorted() []*Job {
	list := make([]*Job, 0, len(s.jobs))
	for _, j := range s.jobs {
		list = append(list, j)
	}
	sort.Slice(list, func(a, b int) bool { return list[a].ID < list[b].ID })
	return list
}

func learnKey(main, rule, command string) string {
	if runtime.GOOS == "windows" {
		main = strings.ToLower(main)
	}
	return main + "|" + rule + "|" + strings.Join(strings.Fields(command), " ")
}

// Add queues a command, or joins an identical one that has not started yet.
func (s *Server) Add(r Submit) (id int, joined bool, err error) {
	if (r.Command == "" && len(r.Argv) == 0) || !filepath.IsAbs(r.Cwd) {
		return 0, false, errors.New("a job needs a command and a full folder path")
	}
	p := config.FindProject(r.Cwd)
	chat := chatTitle(r.Chat)
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Command == "" {
		r.Command = strings.Join(r.Argv, " ")
	}
	if a := s.jobs[r.Parent]; a == nil || !a.Strata || a.State != Running || r.Strata {
		r.Parent = 0
	}
	if r.Parent != 0 {
		r.Quiet = false // it would wait until its agent has ended
	}
	for _, j := range s.sorted() {
		if r.Strata || j.Parent != r.Parent { // a pause may hold only one of them
			continue
		}
		if j.Command != r.Command || j.req.Shell != r.Shell || j.cancelled != "" {
			continue
		}
		// Not started yet, same folder: it will see the same code either way.
		if j.Quiet != r.Quiet {
			continue // one of them may wait for hours
		}
		same := j.State == Queued && config.Same(j.Cwd, r.Cwd)
		if same && r.First {
			j.Priority = max(j.Priority, 1)
		}
		shared := r.ShareKey != "" && r.ShareKey == j.req.ShareKey && config.Same(j.Main, p.Main)
		if same || shared {
			return j.ID, true, nil
		}
	}
	if r.CPU <= 0 {
		r.CPU = 2
	}
	if r.RAMGB <= 0 {
		r.RAMGB = 2
	}
	j := &Job{ID: s.nextID, Command: r.Command, Title: r.Title, Item: config.Item(p), Rule: r.Rule, Project: p.Name, Main: p.Main, Dir: p.Worktree, Cwd: r.Cwd,
		Session: r.Session, Agent: r.Agent, Chat: chat, State: Queued, Shell: r.Shell, Quiet: r.Quiet, CPU: r.CPU, RAMGB: r.RAMGB, Strata: r.Strata, Parent: r.Parent,
		Queued: time.Now(), lastSeen: time.Now(), req: r}
	if r.First {
		j.Priority = 1
	}
	j.Docker = !r.Strata && usesDocker.MatchString(r.Command)
	if r.Strata {
		// Every piece of work is another one, so there is nothing to learn.
	} else if past := s.learned[learnKey(p.Main, r.Rule, r.Command)]; len(past) > 0 {
		j.Measured, j.CPU, j.RAMGB = true, 0.5, 0.25
		for _, c := range past {
			j.CPU, j.RAMGB = max(j.CPU, c.CPU), max(j.RAMGB, c.RAM)
		}
	} else {
		j.CPU = usualCPU(s.history, p.Main, r.Rule, r.CPU)
	}
	s.nextID++
	s.jobs[j.ID] = j
	s.saveActive()
	s.poke()
	return j.ID, false, nil
}

var usesDocker = regexp.MustCompile(`(?i)(^|[\s;&|(/\\"'])docker(-compose)?(\.exe)?["']?\s`)

func (s *Server) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Loop schedules jobs and samples usage until Stop is called.
func (s *Server) Loop() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-tick.C:
			s.sample()
		case <-s.wake:
		}
		s.schedule()
	}
}

func (s *Server) sample() {
	sys := proc.ReadSystem()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reload(false)
	s.unpause(time.Now())
	if d := sys.Total - s.sys.Total; sys.Total > s.sys.Total {
		s.busy = float64(sys.Busy-s.sys.Busy) / float64(d)
	}
	s.sys = sys
	now := time.Now()
	gap := now.Sub(s.vmAt)
	s.look()
	was := s.away
	if s.choose() || was != s.away && s.quietRuns() {
		s.setCaps()
	}
	s.freeze(now)
	dockers := 0
	for _, j := range s.jobs {
		if j.State == Running && j.Docker {
			dockers++
		}
	}
	for _, j := range s.jobs {
		// Nobody can be blamed for not asking while it is paused.
		if j.Waiters > 0 || j.Frozen || j.State == Queued && (s.cfg.Paused || s.cfg.ProjectPaused(j.Main)) {
			j.lastSeen = now
		}
		if o := time.Duration(s.cfg.OrphanMinutes) * time.Minute; o > 0 && now.Sub(j.lastSeen) > o {
			s.cancel(j, fmt.Sprintf("no agent asked for the result for %d minutes", s.cfg.OrphanMinutes))
			continue
		}
		if j.State != Running || j.group == nil {
			continue
		}
		if s.budget.Focus && !j.Frozen {
			j.Slowed = true
			j.slow += gap
		}
		if j.Docker {
			j.vmShared = j.vmShared || dockers > 1
			j.vmNow = max(0, float64(s.vm.RAM)-float64(j.vmRAM)) / proc.GB / float64(dockers)
			j.vmPeak = max(j.vmPeak, j.vmNow)
			j.vmCores = max(0, s.vmRate-j.vmRate) / float64(dockers)
			j.vmCPU += time.Duration(j.vmCores * float64(gap))
		}
		s.measure(j, now)
		size := logSize(j.ID)
		if j.NowCPU >= idleCores || size != j.logged || j.busyAt.IsZero() || s.budget.Focus || j.Frozen {
			j.busyAt, j.logged = now, size
		}
		if j.Quiet {
			s.listen(j, now, false)
		}
		limit := s.cfg.RunLimitMinutes
		if j.Strata {
			limit = 0 // it has a limit of its own, if any
		}
		if limit > 0 && j.req.Limit > 0 {
			limit = j.req.Limit
		}
		if l := time.Duration(limit) * time.Minute; l > 0 && j.ran(now)-j.slow > l {
			s.cancel(j, fmt.Sprintf("it ran longer than the %d minute limit", limit))
		} else if size > s.cfg.MaxLogMB<<20 {
			s.cancel(j, fmt.Sprintf("its log grew past %d MB", s.cfg.MaxLogMB))
		}
	}
	s.note(now)
}

func (s *Server) measure(j *Job, now time.Time) {
	u := j.group.Usage()
	j.NowRAMGB = float64(u.RAM)/proc.GB + j.vmNow
	j.PeakGB = max(j.PeakGB, float64(u.PeakRAM)/proc.GB+j.vmPeak)
	if d := now.Sub(j.sampled); d > 200*time.Millisecond {
		j.NowCPU = max(0, float64(u.CPU-j.cpuTime)/float64(d)) + j.vmCores
		j.sampled, j.cpuTime = now, u.CPU
	}
	if d := j.ran(now); d > 0 {
		j.AvgCPU = float64(u.CPU+j.vmCPU) / float64(d)
	}
}

// held reports whether a job may not start for now, by itself or with its project.
func (s *Server) held(j *Job) bool { return j.Held || j.Parent == 0 && s.cfg.ProjectPaused(j.Main) }

// view is what the scheduler needs to know. The lock must be held.
func (s *Server) view() (lim sched.Limits, running, queued []sched.Job) {
	now := time.Now()
	for _, j := range s.sorted() {
		v := sched.Job{ID: j.ID, Project: j.Main, Dir: j.Dir, Rule: j.Rule, CPU: j.CPU, RAM: j.RAMGB, UsedRAM: j.NowRAMGB,
			UsedCPU: j.recent.peak(), Priority: j.Priority, Held: s.held(j), Quiet: j.Quiet, Docker: j.Docker, Agent: j.Strata, Child: j.Parent != 0, Frozen: j.Frozen, Queued: j.Queued, Started: j.Started}
		if !j.Started.IsZero() {
			v.Started = now.Add(-j.ran(now)) // as if it had never stood still
		}
		if j.State == Running {
			running = append(running, v)
		} else if j.State == Queued {
			queued = append(queued, v)
		}
	}
	lim = sched.Limits{CPU: s.budget.CPU, RAM: s.budget.RAMGB, MinFree: s.budget.MinFreeRAMGB,
		FreeRAM: float64(s.sys.FreeRAM) / proc.GB, MaxJobs: s.cfg.MaxJobs, Agents: s.cfg.Agents,
		RAMWait: time.Duration(s.cfg.RAMWaitMinutes) * time.Minute, StarveWait: 10 * time.Minute, HardRAM: s.cfg.HardRAMLimit}
	if s.budget.Focus {
		lim.NoDocker = "Docker can't be slowed down, so it waits for " + s.budget.Name + " to end"
	}
	if s.budget.Hold {
		lim.Hold = "nothing new starts during " + s.budget.Name
	}
	if s.cfg.Paused {
		lim.Paused = "queue is paused"
		if t := s.cfg.PausedUntil; !t.IsZero() {
			lim.Paused += " until " + t.Local().Format("15:04")
		}
	}
	s.quietLimits(&lim, now)
	return lim, running, queued
}

func (s *Server) schedule() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		now := time.Now()
		lim, running, queued := s.view()
		id, why := sched.Next(now, lim, running, queued, s.last)
		s.settle(why, now)
		for _, j := range s.jobs {
			j.Why, j.Place = why[j.ID], 0
			if j.State == Queued && !j.Held && s.held(j) {
				j.Why = projectPaused
			}
		}
		if id == 0 {
			place := 0
			for _, v := range sched.Order(now, lim, running, queued, s.last) {
				if !v.Held {
					place++
					s.jobs[v.ID].Place = place
				}
			}
			return
		}
		s.start(s.jobs[id])
	}
}

func (s *Server) start(j *Job) {
	now := time.Now()
	j.State, j.Started, j.sampled, j.recent = Running, now, now, recent{at: now}
	s.last[j.Main] = now
	j.Slowed = s.budget.Focus
	j.vmRAM, j.vmRate = s.vm.RAM, s.vmRate
	if j.Quiet {
		s.quietStart(j, now)
	}
	s.saveActive()
	fail := func(err error) {
		s.finish(j, 126, "papercrane couldn't start it: "+err.Error())
	}
	os.Remove(fullPath(j.ID))
	log, err := os.OpenFile(logPath(j.ID), os.O_CREATE|os.O_TRUNC|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		fail(err)
		return
	}
	status := "-"
	if j.req.CheckKey != "" {
		j.statusFile = config.Path("tmp", fmt.Sprintf("%d.status", j.ID))
		status = j.statusFile
	}
	args, script, err := s.command(j)
	if err != nil {
		log.Close()
		fail(err)
		return
	}
	cmd := exec.Command(s.exe, append([]string{"_exec", status}, args...)...)
	cmd.Dir = j.Cwd
	cmd.Env = append(append([]string(nil), j.req.Env...), fmt.Sprintf("PAPERCRANE_JOB=%d", j.ID))
	for k, v := range j.req.RuleEnv {
		cmd.Env = append(cmd.Env, k+"="+strings.TrimSpace(lookup(j.req.Env, k)+" "+v))
	}
	cmd.Stdout, cmd.Stderr = log, log
	proc.Hide(cmd)
	gate, err := cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	log.Close()
	if err != nil {
		fail(err)
		return
	}
	// The helper waits at the gate until it is inside the job group, so no
	// child process can escape the limits.
	g, err := s.root.Add(cmd.Process.Pid)
	if err != nil {
		cmd.Process.Kill()
		go cmd.Wait()
		fail(err)
		return
	}
	j.group = g
	io.WriteString(gate, "go\n")
	gate.Close()
	go func() {
		cmd.Wait()
		code := cmd.ProcessState.ExitCode()
		s.mu.Lock()
		s.measure(j, time.Now())
		if j.Quiet {
			s.listen(j, time.Now(), true)
		}
		s.mu.Unlock()
		g.Close() // ends leftovers such as build daemons
		if script != "" {
			os.Remove(script)
		}
		pipe := pipeline(j.ID)
		var saw Status
		if j.statusFile != "" {
			if b, err := os.ReadFile(j.statusFile); err == nil {
				json.Unmarshal(b, &saw)
			}
			os.Remove(j.statusFile)
		}
		result := j.result(code, pipe)
		// Where filters hide how a part ended, its output may still tell.
		hidden := len(j.req.Taps)
		if j.req.Piped && (len(pipe) > 1 || j.req.Shell == "powershell") {
			hidden--
		}
		var tests []string
		sure := false
		if !j.Strata && (result == checkFailed || code == 0 && hidden > 0) {
			tests, sure = failedTests(j.ID, result != checkFailed)
		}
		s.mu.Lock()
		if j.req.Piped && len(pipe) > 1 {
			// 141 means the filter stopped reading, which says nothing.
			if code == 0 && pipe[1] != 0 && pipe[1] != 141 {
				j.Hidden = pipe[1]
			}
			j.Filtered = code != 0 && pipe[1] == 0
		}
		note := ""
		if j.req.Early && code == 0 && len(pipe) > 1 && pipe[1] != 0 && pipe[1] != 141 {
			note = fmt.Sprintf("the command before the filter returned %d. Either it failed, or it was cut off because the filter stopped reading.", pipe[1])
		}
		if j.Suspect = code == 0 && j.Hidden == 0 && hidden > 0 && sure; !j.Suspect && result != checkFailed {
			tests = nil
		}
		if j.cancelled == "" {
			j.Tests = tests
			s.judge(j, result, saw)
		}
		s.finish(j, code, note)
		s.mu.Unlock()
	}()
}

// Status is what the helper process saw around a check.
type Status struct {
	Before string   `json:"before"`
	After  string   `json:"after"`
	Run    snap.Run `json:"run"`
}

func pipePath(id int) string { return config.Path("tmp", fmt.Sprintf("%d.pipe", id)) }

// pipeline reads the exit codes that a bash script left: its own, then one for
// each command of its last pipeline. It is empty if the script ended early.
func pipeline(id int) []int {
	defer os.Remove(pipePath(id))
	b, err := os.ReadFile(pipePath(id))
	if err != nil {
		return nil
	}
	var codes []int
	for _, f := range strings.Fields(string(b)) {
		n, err := strconv.Atoi(f)
		if err != nil {
			return nil
		}
		codes = append(codes, n)
	}
	return codes
}

func lookup(env []string, key string) string {
	for _, e := range env {
		if k, v, ok := strings.Cut(e, "="); ok && (k == key || runtime.GOOS == "windows" && strings.EqualFold(k, key)) {
			return v
		}
	}
	return ""
}

// command writes the shell script to a file, which avoids every quoting trap.
func (s *Server) command(j *Job) (args []string, script string, err error) {
	r := j.req
	switch r.Shell {
	case "argv":
		return r.Argv, "", nil
	case "bash":
		script = config.Path("tmp", fmt.Sprintf("%d.sh", j.ID))
		// If tee is missing or can't write, the output still goes on.
		text := tapped(r, "{ tee -a "+shellQuote(fullPath(j.ID))+" 2>/dev/null || cat; } |") + "\n"
		// The trap notes how everything ended. It goes in front, because after an
		// unfinished heredoc it would become part of the text.
		file := "papercrane_f=" + shellQuote(pipePath(j.ID))
		const note = `{ papercrane_s=("$?" "${PIPESTATUS[@]}"); set +x; } 2>/dev/null; printf "%s " "${papercrane_s[@]}" 2>/dev/null >"$papercrane_f"`
		if strings.HasSuffix(strings.TrimRight(r.Command, "\n"), "\\") {
			// Whatever follows would become part of the last line.
		} else if ownTrap.MatchString(r.Command) {
			text = file + "; " + text + note + "; exit \"${papercrane_s[0]}\"\n"
		} else {
			text = file + "; trap '" + note + "' EXIT; " + text
		}
		err = os.WriteFile(script, []byte(text), 0o600)
		return []string{r.ShellPath, filepath.ToSlash(script)}, script, err
	case "powershell":
		script = config.Path("tmp", fmt.Sprintf("%d.ps1", j.ID))
		// The byte order mark makes Windows PowerShell read the file as UTF-8.
		body := "\ufeff" + utf8Output(r.Command) + tapped(r, "Tee-Object -Append -FilePath '"+strings.ReplaceAll(fullPath(j.ID), "'", "''")+"' |") + "\n$papercraneOk = $?\nif ($null -ne $LASTEXITCODE) { exit $LASTEXITCODE }\nif (-not $papercraneOk) { exit 1 }\n"
		err = os.WriteFile(script, []byte(body), 0o600)
		return []string{r.ShellPath, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script}, script, err
	}
	return nil, "", fmt.Errorf("unknown shell %q", r.Shell)
}

// A command that sets its own exit trap would replace ours.
var ownTrap = regexp.MustCompile(`(?s)\btrap\b.*?\b(?:EXIT|0)\b`)

// These must come first in a PowerShell script, after comments at most.
var mustLead = regexp.MustCompile(`(?is)^(\s|#[^\n]*\n|<#.*?#>)*(using\s|param\s*\(|\[CmdletBinding)`)

// utf8Output makes a PowerShell script write UTF-8. A job's console starts with
// the old code page of the PC, which turns most other letters into question marks.
func utf8Output(script string) string {
	if mustLead.MatchString(script) {
		return ""
	}
	return "try { [Console]::OutputEncoding = New-Object Text.UTF8Encoding $false } catch {}; "
}

func shellQuote(path string) string {
	return "'" + strings.ReplaceAll(filepath.ToSlash(path), "'", `'\''`) + "'"
}

// tapped adds a command that copies its input at each tap.
func tapped(r Submit, copier string) string {
	cmd := r.Command
	for i := len(r.Taps) - 1; i >= 0; i-- {
		if at := r.Taps[i]; at > 0 && at <= len(cmd) {
			cmd = cmd[:at] + " " + copier + cmd[at:]
		}
	}
	return cmd
}

func (s *Server) finish(j *Job, code int, note string) {
	j.Ended, j.Exit, j.Note, j.Why, j.Place = time.Now(), code, note, "", 0
	j.goOn(j.Ended)
	j.NowCPU, j.NowRAMGB = 0, 0
	switch {
	case note == restarting:
		j.State = Lost
	case j.cancelled != "":
		j.State, j.Note = Cancelled, j.cancelled
		if j.Exit == 0 {
			j.Exit = 1
		}
	case code == 0:
		j.State = Passed
		if j.PeakGB == 0 || j.Slowed || j.vmShared || j.Strata {
			break // not measured, or not a fair measurement
		}
		// Only successful runs show what the whole build needs.
		k := learnKey(j.Main, j.Rule, j.Command)
		c := cost{CPU: max(0.5, halfUp(j.AvgCPU)), RAM: max(0.25, j.PeakGB*1.15)}
		if j.squeezed*10 > j.ran(j.Ended) {
			// It may need more than it got. Learning that would let in more jobs
			// next time, and teach an even smaller number.
			c.CPU = max(c.CPU, j.CPU)
		}
		if j.Docker {
			// Docker's machine keeps memory it once took, so growth can only
			// show that the guess was too low.
			c.RAM = max(c.RAM, j.req.RAMGB)
		}
		past := append(s.learned[k], c)
		s.learned[k] = past[max(0, len(past)-5):]
		config.WriteJSON(config.Path("learned.json"), s.learned)
	default:
		j.State = Failed
	}
	delete(s.jobs, j.ID)
	if j.Strata {
		for _, c := range s.sorted() {
			if c.Parent == j.ID {
				s.cancel(c, fmt.Sprintf("the agent in job %d ended", j.ID))
			}
		}
	}
	if j.Quiet && !j.Started.IsZero() {
		s.quietEnd(j)
	}
	s.record(j)
	s.saveActive()
	s.poke()
}

// cancel must be called with the lock held.
func (s *Server) cancel(j *Job, why string) {
	if j.done() || j.cancelled != "" {
		return
	}
	j.cancelled = why
	if j.State == Queued {
		s.finish(j, 130, why)
	} else if j.group != nil {
		j.group.Kill()
	}
}

// find returns an active or finished job. The lock must be held.
func (s *Server) find(id int) *Job {
	if j := s.jobs[id]; j != nil {
		return j
	}
	for i := len(s.history) - 1; i >= 0; i-- {
		if s.history[i].ID == id {
			return s.history[i]
		}
	}
	for _, j := range s.leaving {
		if j.ID == id {
			return j
		}
	}
	return nil
}

// Stop ends the service. Without force it refuses while jobs are active. With
// keep, as for an update, the next service takes over the waiting ones.
func (s *Server) Stop(force, keep bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.jobs); n > 0 && !force {
		return fmt.Errorf("%d jobs are still active; use --force to end them", n)
	}
	if keep {
		keep = s.keep() == nil
	}
	for _, j := range s.sorted() {
		if j.State == Queued && !keep {
			s.finish(j, 75, restarting) // the waiting command puts itself back in the queue
			continue
		}
		s.cancel(j, "papercrane was stopped")
	}
	s.stopOnce.Do(func() { close(s.stop) })
	return nil
}
