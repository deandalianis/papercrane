package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/deandalianis/papercrane/internal/agent"
	"github.com/deandalianis/papercrane/internal/client"
	"github.com/deandalianis/papercrane/internal/config"
	"github.com/deandalianis/papercrane/internal/proc"
	"github.com/deandalianis/papercrane/internal/server"
)

// The test binary doubles as papercrane and as a fake build tool, so these tests
// also run on Windows without any other program installed.
func TestMain(m *testing.M) {
	proc.VMs = []string{"papercrane-test-vm"}
	if strings.HasPrefix(filepath.Base(os.Args[0]), "claude") {
		os.Exit(fakeClaude())
	}
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-test.") {
		if os.Args[1] == "fake" {
			fake(os.Args[2:])
		}
		os.Exit(run(os.Args[1:]))
	}
	// These tests may themselves run as a job. Inside one, nothing is queued.
	os.Unsetenv("PAPERCRANE_JOB")
	os.Unsetenv(agent.JobVar)
	for _, v := range []string{"FIRST", "FRESH", "QUIET"} {
		os.Unsetenv("PAPERCRANE_" + v)
	}
	os.Exit(m.Run())
}

// fake SECONDS MB EXIT [child file]: hold memory, print, maybe leave a child.
func fake(a []string) {
	var sec float64
	var mb, code int
	fmt.Sscan(a[0], &sec)
	fmt.Sscan(a[1], &mb)
	fmt.Sscan(a[2], &code)
	if len(a) > 3 && a[3] == "spin" {
		for i := 0; i < runtime.NumCPU(); i++ {
			go func() {
				for {
				}
			}()
		}
	} else if len(a) == 4 { // a grandchild that writes for as long as it lives
		c := exec.Command(os.Args[0], "fake", "60", "0", "0")
		c.Env = append(os.Environ(), "HEARTBEAT="+a[3])
		c.Start()
	}
	hold := make([]byte, mb<<20)
	for i := range hold {
		hold[i] = byte(i)
	}
	fmt.Println("start", a[0])
	if b, err := os.ReadFile(os.Getenv("FAKE_LOG")); err == nil {
		os.Stdout.Write(b)
	}
	end := time.Now().Add(time.Duration(sec * float64(time.Second)))
	for time.Now().Before(end) {
		if h := os.Getenv("HEARTBEAT"); h != "" {
			os.WriteFile(h, []byte(time.Now().Format(time.RFC3339Nano)), 0o600)
		}
		time.Sleep(50 * time.Millisecond)
	}
	fmt.Fprintln(os.Stderr, "end")
	runtime.KeepAlive(hold)
	os.Exit(code)
}

type env struct {
	t    *testing.T
	vars []string
	port int
	dir  string
}

func setup(t *testing.T, edit func(*config.Config)) *env {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	home, dir := t.TempDir(), t.TempDir()
	t.Setenv("PAPERCRANE_HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude"))
	t.Setenv("PAPERCRANE_START_MENU", filepath.Join(home, "menu"))
	c := config.Default(64)
	c.Port, c.CPU, c.RAMGB, c.MinFreeRAMGB = port, float64(runtime.NumCPU()), 8, 0
	// What somebody does on this PC must not change results.
	c.AwayMinutes, c.DetectDemanding = 0, false
	if edit != nil {
		edit(&c)
	}
	if err := config.Save(c); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, port: port, dir: dir, vars: os.Environ()}
	t.Cleanup(func() {
		// The service works in its home folder, and Windows keeps a folder that
		// a process works in. A waiting command may also start the service again.
		for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			e.cmd("", "stop", "--force").Run()
			if os.RemoveAll(home) == nil && os.RemoveAll(dir) == nil && e.free() {
				return
			}
		}
	})
	e.must("start")
	return e
}

// free reports whether no service has the port.
func (e *env) free() bool {
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", e.port))
	if err == nil {
		l.Close()
	}
	return err == nil
}

// down stops the service and waits until it has let go of its port.
func (e *env) down() {
	e.t.Helper()
	e.must("stop", "--force")
	for i := 0; i < 300; i++ {
		if e.free() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	e.t.Fatal("the service didn't stop")
}

// end kills a program and waits for it, because Windows keeps the file of a
// running one.
func end(c *exec.Cmd) {
	c.Process.Kill()
	c.Wait()
}

func (e *env) cmd(sub string, args ...string) *exec.Cmd {
	c := exec.Command(os.Args[0], args...)
	c.Dir, c.Env = filepath.Join(e.dir, sub), e.vars
	os.MkdirAll(c.Dir, 0o755)
	return c
}

func (e *env) must(args ...string) string {
	e.t.Helper()
	b, err := e.cmd("", args...).CombinedOutput()
	if err != nil {
		e.t.Fatalf("%v: %v\n%s", args, err, b)
	}
	return string(b)
}

func (e *env) state() server.State {
	e.t.Helper()
	b, _ := os.ReadFile(config.Path("token"))
	q, _ := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/api/state", e.port), nil)
	q.Header.Set("Authorization", "Bearer "+string(b))
	r, err := http.DefaultClient.Do(q)
	if err != nil {
		e.t.Fatal(err)
	}
	defer r.Body.Close()
	var s server.State
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *env) until(what string, ok func(server.State) bool) server.State {
	e.t.Helper()
	for i := 0; i < 200; i++ {
		if s := e.state(); ok(s) {
			return s
		}
		time.Sleep(100 * time.Millisecond)
	}
	b, _ := json.Marshal(e.state().Active)
	e.t.Fatalf("timed out waiting: %s\n%s", what, b)
	return server.State{}
}

func count(s server.State, st string) (n int) {
	for _, j := range s.Active {
		if j.State == st {
			n++
		}
	}
	return n
}

func (e *env) build(sub string, cpu, ram string, a ...string) *exec.Cmd {
	return e.cmd(sub, append([]string{"run", "--cpu", cpu, "--ram", ram, "--", os.Args[0], "fake"}, a...)...)
}

func TestOutputAndExitCode(t *testing.T) {
	e := setup(t, nil)
	b, err := e.build("", "1", "1", "0.1", "1", "7").CombinedOutput()
	x, ok := err.(*exec.ExitError)
	if !ok || x.ExitCode() != 7 || !strings.Contains(string(b), "start 0.1") || !strings.Contains(string(b), "end") {
		t.Fatalf("got %v\n%s", err, b)
	}
	if h := e.state().History; len(h) != 1 || h[0].State != server.Failed || h[0].Exit != 7 {
		t.Fatalf("got %+v", h)
	}
}

func TestBudgetHoldsAndCanChangeLive(t *testing.T) {
	e := setup(t, func(c *config.Config) { c.CPU, c.RAMGB = 2, 4 })
	var cmds []*exec.Cmd
	for i := 0; i < 5; i++ {
		c := e.build(fmt.Sprint("p", i), "1", "2", "4", "1", "0")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, c)
	}
	s := e.until("two running and three waiting", func(s server.State) bool {
		return count(s, server.Running) == 2 && count(s, server.Queued) == 3
	})
	for _, j := range s.Active {
		if j.State == server.Queued && j.Why == "" {
			t.Errorf("job %d waits without a reason", j.ID)
		}
	}
	e.must("pause", "--drain")
	e.until("the running jobs to end", func(s server.State) bool { return count(s, server.Running) == 0 })
	time.Sleep(1500 * time.Millisecond)
	if n := count(e.state(), server.Running); n != 0 {
		t.Fatalf("%d jobs started while paused", n)
	}
	e.must("budget", "--ram", "2")
	e.must("resume")
	s = e.until("one running", func(s server.State) bool { return count(s, server.Running) == 1 })
	if s.Config.RAMGB != 2 {
		t.Fatalf("budget is %v", s.Config.RAMGB)
	}
	for _, c := range cmds {
		if err := c.Wait(); err != nil {
			t.Error(err)
		}
	}
}

func TestQueueShowsPlaces(t *testing.T) {
	e := setup(t, func(c *config.Config) { c.CPU, c.RAMGB = 2, 8 })
	var cmds []*exec.Cmd
	for i := 1; i <= 4; i++ {
		c := e.build(fmt.Sprint("p", i), "2", "1", "60", "1", "0")
		var out bytes.Buffer
		c.Stdout, c.Stderr = &out, &out
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, c)
		e.until("the next job", func(s server.State) bool { return len(s.Active) == i && count(s, server.Running) == 1 })
	}
	id := func(i int) int { return e.state().Active[i].ID }
	tok, _ := os.ReadFile(config.Path("token"))
	q, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/api/jobs/%d/hold", e.port, id(1)), nil)
	q.Header.Set("Authorization", "Bearer "+string(tok))
	if r, err := http.DefaultClient.Do(q); err != nil || r.StatusCode != 200 {
		t.Fatal(r, err)
	}
	e.must("bump", fmt.Sprint(id(3)))
	e.until("the new places", func(s server.State) bool {
		a := s.Active
		return a[0].Place == 0 && a[1].Place == 0 && a[2].Place == 2 && a[3].Place == 1
	})
	out := e.must("status")
	var order []string
	for _, m := range regexp.MustCompile(`(?m)^ *(\d+)  (?:running|waiting)`).FindAllStringSubmatch(out, -1) {
		order = append(order, m[1])
	}
	if want := []string{"1", "4", "3", "2"}; !slices.Equal(order, want) || !strings.Contains(out, "number 1: needs") {
		t.Errorf("got %v, want %v\n%s", order, want, out)
	}
	for i := len(cmds) - 1; i >= 0; i-- { // the running one last, so that no other starts
		e.must("cancel", fmt.Sprint(id(i)))
	}
	for _, c := range cmds {
		c.Wait()
	}
}

// A script may call `papercrane run` itself, where no hook reads what is in front.
func TestRunReadsItsEnvironment(t *testing.T) {
	e := setup(t, nil)
	e.must("pause", "--drain") // so that all of them wait
	var cmds []*exec.Cmd
	add := func(vars []string, args ...string) {
		t.Helper()
		n := len(cmds) + 1
		c := e.cmd(fmt.Sprint("p", n), append([]string{"run"}, args...)...)
		c.Env = append(slices.Clone(e.vars), vars...)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, c)
		e.until("the next job", func(s server.State) bool { return len(s.Active) == n })
	}
	ticket := func(id string) string {
		if err := client.SaveTicket(id, client.Ticket{Command: "fake", Argv: []string{os.Args[0], "fake", "0", "1", "0"}, Shell: "argv", Share: true, CPU: 1, RAMGB: 1}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	job := []string{"--", os.Args[0], "fake", "0", "1", "0"}
	add(nil, job...)
	add([]string{"PAPERCRANE_FIRST=0", "PAPERCRANE_QUIET=0"}, job...)
	add([]string{"PAPERCRANE_FIRST=1"}, job...)
	add([]string{"PAPERCRANE_QUIET=1"}, job...)
	add([]string{"PAPERCRANE_FIRST=1"}, "--ticket", ticket("00000000000a"))
	add([]string{"PAPERCRANE_QUIET=1"}, "--ticket", ticket("00000000000b"))
	for i, want := range []struct{ first, quiet bool }{{}, {}, {first: true}, {quiet: true}, {first: true}, {quiet: true}} {
		if j := e.state().Active[i]; (j.Priority > 0) != want.first || j.Quiet != want.quiet {
			t.Errorf("job %d: priority %d, quiet %v, want %+v", j.ID, j.Priority, j.Quiet, want)
		}
	}
	e.must("stop", "--force")
	for _, c := range cmds {
		c.Process.Kill()
		c.Wait()
	}
}

// What was asked of one job says nothing about those that its command starts.
func TestJobsDontInheritWhatWasAskedOfOne(t *testing.T) {
	e := setup(t, nil)
	show := []string{"run", "--", "env"}
	if runtime.GOOS == "windows" {
		show = []string{"run", "--", "set", "PAPERCRANE_"}
	}
	for _, inside := range []string{"", "7"} { // queued, and run directly inside a job
		c := e.cmd("", show...)
		c.Env = append(slices.Clone(e.vars), "PAPERCRANE_FIRST=1", "PAPERCRANE_FRESH=1", "PAPERCRANE_QUIET=1", "PAPERCRANE_JOB="+inside)
		b, err := c.CombinedOutput()
		if out := string(b); err != nil || !strings.Contains(out, "PAPERCRANE_JOB=") || regexp.MustCompile(`PAPERCRANE_(FIRST|FRESH|QUIET)=`).MatchString(out) {
			t.Errorf("inside %q: %v\n%s", inside, err, out)
		}
	}
}

func TestStatusSaysWhenAJobStarts(t *testing.T) {
	for _, c := range []struct {
		j    server.Job
		want string
	}{
		{server.Job{Why: "on hold", Held: true}, "on hold"},
		{server.Job{Why: "x", Place: 3}, "number 3: x"},
		{server.Job{Why: "x", Place: 3, StartsIn: 20}, "number 3, starts in about 1 min: x"},
		{server.Job{Why: "x", Place: 3, StartsIn: 290}, "number 3, starts in about 5 min: x"},
		{server.Job{Place: 1}, "number 1"},
		{server.Job{Why: "x", StartsIn: 20}, "x"},
	} {
		if got := waiting(c.j); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestCancelEndsEverythingItStarted(t *testing.T) {
	e := setup(t, nil)
	beat := filepath.Join(e.dir, "beat")
	c := e.build("", "1", "1", "60", "1", "0", beat)
	var out bytes.Buffer
	c.Stderr = &out
	c.Start()
	e.until("a heartbeat", func(server.State) bool { _, err := os.Stat(beat); return err == nil })
	e.must("cancel", fmt.Sprint(e.state().Active[0].ID))
	if c.Wait() == nil || !strings.Contains(out.String(), "cancelled by the user") {
		t.Fatalf("got %q", out.String())
	}
	quiet(t, beat)
}

func TestLeftoversEndWithTheJob(t *testing.T) {
	e := setup(t, nil)
	beat := filepath.Join(e.dir, "beat")
	if b, err := e.build("", "1", "1", "1", "1", "0", beat).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	quiet(t, beat)
}

func quiet(t *testing.T, beat string) {
	t.Helper()
	time.Sleep(300 * time.Millisecond)
	a, _ := os.ReadFile(beat)
	time.Sleep(700 * time.Millisecond)
	b, _ := os.ReadFile(beat)
	if len(a) == 0 || !bytes.Equal(a, b) {
		t.Fatalf("a child process survived: %q %q", a, b)
	}
}

func TestLearnsRealUse(t *testing.T) {
	if os.Getenv("PAPERCRANE_EMULATED") != "" {
		t.Skip("this system doesn't report usage per job")
	}
	e := setup(t, nil)
	for i := 0; i < 2; i++ {
		if b, err := e.build("", "2", "6", "1.5", "300", "0").CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, b)
		}
	}
	h := e.state().History
	if h[1].Measured || !h[0].Measured || h[0].RAMGB > 3 || h[1].PeakGB < 0.25 {
		t.Fatalf("first %+v\nsecond %+v", h[1], h[0])
	}
}

func TestNewCommandsAskForWhatTheirToolTook(t *testing.T) {
	if os.Getenv("PAPERCRANE_EMULATED") != "" {
		t.Skip("this system doesn't report usage per job")
	}
	e := setup(t, func(c *config.Config) { c.CPU = 8 })
	for i := 1; i <= 4; i++ {
		id := fmt.Sprintf("0123456789b%d", i)
		if err := client.SaveTicket(id, client.Ticket{Command: fmt.Sprintf("gradlew part%d", i), Argv: []string{os.Args[0], "fake", "1.5", "50", "0"},
			Shell: "argv", Rule: "gradle", CPU: 8, RAMGB: 1, HoldSecond: 570}); err != nil {
			t.Fatal(err)
		}
		if b, err := e.cmd("", "run", "--ticket", id).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, b)
		}
	}
	h := e.state().History
	if h[1].CPU != 8 || h[0].CPU != 4 || h[0].Measured || h[0].RAMGB != 1 {
		t.Fatalf("third %+v\nfourth %+v", h[1], h[0])
	}
}

func TestIdenticalWaitingJobsShareARun(t *testing.T) {
	e := setup(t, nil)
	e.must("pause")
	a, b := e.build("x", "1", "1", "0.2", "1", "0"), e.build("x", "1", "1", "0.2", "1", "0")
	a.Start()
	e.until("one waiting", func(s server.State) bool { return count(s, server.Queued) == 1 })
	b.Start()
	e.until("two watchers", func(s server.State) bool { return len(s.Active) == 1 && s.Active[0].Waiters == 2 })
	e.must("resume")
	if a.Wait() != nil || b.Wait() != nil || len(e.state().History) != 1 {
		t.Fatalf("history: %+v", e.state().History)
	}
}

func TestServiceCrash(t *testing.T) {
	e := setup(t, nil)
	c := e.build("", "1", "1", "20", "1", "0")
	c.Start()
	id := e.until("running", func(s server.State) bool { return count(s, server.Running) == 1 }).Active[0].ID
	e.down()
	if c.Wait() == nil {
		t.Fatal("a build cut short must not look like a success")
	}
	e.must("start")
	if h := e.state().History; len(h) != 1 || h[0].ID != id || h[0].State == server.Passed {
		t.Fatalf("got %+v", h)
	}
}

func hook1(t *testing.T, e *env, ev map[string]any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(ev)
	c := e.cmd("", "hook")
	c.Stdin = bytes.NewReader(b)
	out, err := c.Output()
	if err != nil {
		t.Fatal(err)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil
	}
	var r map[string]any
	if err := json.Unmarshal(out, &r); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	h, _ := r["hookSpecificOutput"].(map[string]any)
	return h
}

func TestHook(t *testing.T) {
	e := setup(t, nil)
	proj := filepath.Join(e.dir, "shop")
	os.MkdirAll(filepath.Join(proj, ".git"), 0o755)
	os.MkdirAll(filepath.Join(proj, ".claude"), 0o755)
	os.WriteFile(filepath.Join(proj, ".claude", "settings.json"), []byte(`{"permissions":{"allow":["Bash(npm test:*)"],"ask":["Bash(cargo *)"],"deny":["Bash(npm run build:prod *)"]}}`), 0o644)
	ev := func(cmd string) map[string]any {
		return map[string]any{"tool_name": "Bash", "session_id": "s1", "cwd": proj, "tool_input": map[string]any{"command": cmd, "description": "keep me", "timeout": 5000}}
	}
	if hook1(t, e, ev("npm test")) != nil {
		t.Fatal("a project that isn't managed must be left alone")
	}
	e.must("enable", proj)
	for cmd, want := range map[string]string{
		"npm test":                         "allow",
		"npm test -- --run 2>&1 | tail -5": "allow",
		"npm test && rm -rf /tmp/x":        "",
		"npm test > ../../secret":          "",
		"npm test $(curl evil)":            "",
		"npm run lint":                     "",
		"cargo build":                      "ask",
	} {
		h := hook1(t, e, ev(cmd))
		if h == nil {
			t.Errorf("%q wasn't queued", cmd)
			continue
		}
		got, _ := h["permissionDecision"].(string)
		in := h["updatedInput"].(map[string]any)
		if got != want || in["description"] != "keep me" || in["timeout"] != 600000.0 || !strings.Contains(in["command"].(string), "run --ticket") {
			t.Errorf("%q: decision %q, want %q, input %v", cmd, got, want, in)
		}
	}
	for _, cmd := range []string{"npm run build:prod", "cd . && npm run build:prod --x", "npm run dev", "ls -la"} {
		if h := hook1(t, e, ev(cmd)); h != nil {
			t.Errorf("%q must be left to Claude Code, got %v", cmd, h)
		}
	}
	bg := ev("npm test")
	bg["tool_input"].(map[string]any)["run_in_background"] = true
	h := hook1(t, e, bg)
	in := h["updatedInput"].(map[string]any)
	id := regexp.MustCompile(`--ticket (\w+)`).FindStringSubmatch(in["command"].(string))[1]
	b, _ := os.ReadFile(config.Path("tickets", id+".json"))
	if in["timeout"] != 5000.0 || !strings.Contains(string(b), `"hold_seconds": 0`) || !strings.Contains(string(b), `"command": "npm test"`) {
		t.Errorf("background: %v %s", in, b)
	}
	exe, _ := os.Executable()
	h = hook1(t, e, ev(fmt.Sprintf(`"%s" wait 3`, filepath.ToSlash(exe))))
	if h == nil || h["permissionDecision"] != "allow" {
		t.Errorf("waiting wasn't allowed: %v", h)
	}
	if h = hook1(t, e, ev(fmt.Sprintf(`"%s" status`, filepath.ToSlash(exe)))); h == nil || h["permissionDecision"] != "allow" {
		t.Errorf("looking at the queue wasn't allowed: %v", h)
	}
	for _, cmd := range []string{`"%s" status; rm -rf x`, `"%s" stop`, `"%s" wait 3; rm -rf x`, `"%s" run -- rm -rf x`} {
		if h := hook1(t, e, ev(fmt.Sprintf(cmd, filepath.ToSlash(exe)))); h != nil {
			t.Errorf("%s must not be approved", cmd)
		}
	}
	ticket := func(h map[string]any) string {
		if h == nil {
			return "not queued"
		}
		c := h["updatedInput"].(map[string]any)["command"].(string)
		b, _ := os.ReadFile(config.Path("tickets", regexp.MustCompile(`--ticket (\w+)`).FindStringSubmatch(c)[1]+".json"))
		return string(b)
	}
	h = hook1(t, e, ev("PAPERCRANE_FIRST=1 PAPERCRANE_FRESH=1 npm test"))
	if s := ticket(h); !strings.Contains(s, `"first": true`) || strings.Contains(s, `"reuse"`) || !strings.Contains(s, `"command": "npm test"`) || h["permissionDecision"] != "allow" {
		t.Errorf("options: %v %s", h, s)
	}
	if hook1(t, e, ev("python tools/run_tests.py")) != nil {
		t.Error("an unknown script was queued")
	}
	os.WriteFile(filepath.Join(proj, "AGENTS.md"), []byte("## Workflow settings\r\n\r\n- Owner: Sam\r\n- Test command: `python tools/run_tests.py`\r\n"), 0o644)
	if s := ticket(hook1(t, e, ev("cd . && PAPERCRANE_FIRST=1 python tools/run_tests.py --train"))); !strings.Contains(s, `"rule": "project-tests"`) || !strings.Contains(s, `"first": true`) || !strings.Contains(s, "180") {
		t.Errorf("the project's test command: %s", s)
	} // Marked as a measurement, a command that no rule knows is queued too.
	if s := ticket(hook1(t, e, ev("cd . && PAPERCRANE_QUIET=1 python tools/perf_scene.py --flood"))); !strings.Contains(s, `"quiet": true`) || !strings.Contains(s, `"command": "python tools/perf_scene.py --flood"`) || strings.Contains(s, `"reuse"`) {
		t.Errorf("got %s", s)
	}

	os.WriteFile(filepath.Join(proj, ".papercrane.json"), []byte(`{"rules":[{"name":"pack","match":"^pack\\b","cpu":1,"ram_gb":1}]}`), 0o644)
	if hook1(t, e, ev("tools/pack all")) == nil {
		t.Error("the project's own rules weren't used")
	}
}

func TestStatusPageIsProtected(t *testing.T) {
	e := setup(t, nil)
	base := fmt.Sprintf("http://127.0.0.1:%d", e.port)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	do := func(method, path, origin, host string) int {
		q, _ := http.NewRequest(method, base+path, strings.NewReader(`{"paused":true}`))
		if origin != "" {
			q.Header.Set("Origin", origin)
		}
		if host != "" {
			q.Host = host
		}
		r, err := c.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, r.Body)
		r.Body.Close()
		return r.StatusCode
	}
	if do("GET", "/api/state", "", "") != 401 || do("POST", "/api/submit", base, "") != 401 {
		t.Fatal("a stranger got in")
	}
	b, _ := os.ReadFile(config.Path("token"))
	q, _ := http.NewRequest("POST", base+"/api/login-code", nil)
	q.Header.Set("Authorization", "Bearer "+string(b))
	r, err := http.DefaultClient.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	var a struct{ Code string }
	json.NewDecoder(r.Body).Decode(&a)
	r.Body.Close()
	login := "/login?code=" + url.QueryEscape(a.Code)
	if do("GET", login, "", "") != 200 || do("GET", login, "", "") != 401 {
		t.Fatal("a sign-in link must work exactly once")
	}
	if do("GET", "/", "", "") != 200 || do("POST", "/api/settings", base, "") != 200 {
		t.Fatal("the page doesn't work after signing in")
	}
	if do("POST", "/api/settings", "http://127.0.0.1:3000", "") != 401 || do("POST", "/api/settings", "", "") != 401 {
		t.Fatal("another site could change settings")
	}
	if do("POST", "/api/submit", base, "") != 401 {
		t.Fatal("the page must not be able to run commands")
	}
	if do("GET", "/", "", "evil.example") != 403 {
		t.Fatal("another host name got in")
	}
}

func TestInstallKeepsOtherSettings(t *testing.T) {
	e := setup(t, nil)
	path := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "settings.json")
	os.MkdirAll(filepath.Dir(path), 0o755)
	const before = `{"zeta":1,"hooks":{"Stop":[{"hooks":[{"type":"command","command":"a && b"}]}],"PreToolUse":[{"matcher":"Edit","hooks":[]}]},"alpha":"<x>"}`
	os.WriteFile(path, []byte(before), 0o644)
	e.must("install")
	e.must("install")
	b, _ := os.ReadFile(path)
	s := string(b)
	if strings.Count(s, `"Bash|PowerShell"`) != 1 || !strings.Contains(s, "a && b") || !strings.Contains(s, "<x>") ||
		strings.Index(s, "zeta") > strings.Index(s, "hooks") || strings.Index(s, "hooks") > strings.Index(s, "alpha") {
		t.Fatalf("got %s", s)
	}
	e.must("uninstall")
	b, _ = os.ReadFile(path)
	var x, y any
	json.Unmarshal(b, &x)
	json.Unmarshal([]byte(before), &y)
	if fmt.Sprint(x) != fmt.Sprint(y) {
		t.Fatalf("uninstall left %s", b)
	}
	os.WriteFile(path, []byte(`{broken`), 0o644)
	if out, err := e.cmd("", "uninstall").CombinedOutput(); err == nil {
		t.Fatalf("a broken file must be refused: %s", out)
	}
	if b, _ := os.ReadFile(path); string(b) != `{broken` {
		t.Fatal("a broken file was changed")
	}
}

// Setup without questions, then the switch for starting with Windows in the
// command line, and uninstall.
func TestGuidedSetup(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the shortcuts are for Windows")
	}
	e := setup(t, nil)
	link := filepath.Join(os.Getenv("PAPERCRANE_START_MENU"), "Startup", "papercrane.lnk")
	there := func() bool { _, err := os.Stat(link); return err == nil }
	out := e.must("setup", "--yes", "--no-path", "--no-page")
	if c, err := config.Load(config.Default(16)); err != nil || !c.AllProjects || !there() {
		t.Fatalf("all projects %v, starts with Windows %v: %s", c.AllProjects, there(), out)
	}
	if out := e.must("startup", "off"); there() || !strings.Contains(out, "first build") {
		t.Fatalf("still on: %s", out)
	}
	if out := e.must("startup", "on"); !there() || !strings.Contains(out, "when you sign in") {
		t.Fatalf("not on: %s", out)
	}
	// What was decided stays, also when setup runs again for an update.
	e.must("startup", "off")
	e.must("disable", "--all")
	if out := e.must("setup", "--no-path", "--no-page"); there() || strings.Contains(out, "[Y/n]") {
		t.Fatalf("setup asked again or turned it on: %s", out)
	}
	if c, _ := config.Load(config.Default(16)); c.AllProjects {
		t.Fatal("setup turned all projects on again")
	}
	e.must("startup", "on")
	e.must("uninstall")
	if there() {
		t.Fatal("uninstall left the shortcut")
	}
}

// A command goes through the hook, a real bash, a time limit and `wait`.
func TestHookToResultInBash(t *testing.T) {
	if runtime.GOOS == "windows" {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("needs Git Bash")
		}
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("needs bash")
	}
	e := setup(t, nil)
	os.MkdirAll(filepath.Join(e.dir, "my app", "sub"), 0o755)
	e.must("enable", e.dir)
	os.WriteFile(filepath.Join(e.dir, "my app", "sub", "Makefile.sh"), nil, 0o644)
	script := `cd "my app/sub" && export WHO='a "b" $c' && make() { echo "in $(basename "$PWD") for $WHO"; sleep "$1"; return 5; }; make 3 | cat; make 0`
	// The function is defined inside the queued part, so no real make is needed.
	h := hook1(t, e, map[string]any{"tool_name": "Bash", "cwd": e.dir, "tool_input": map[string]any{"command": script}})
	if h == nil {
		t.Fatal("not queued")
	}
	cmd := h["updatedInput"].(map[string]any)["command"].(string)
	go1 := func(c string) (string, int) {
		x := exec.Command(bash, "-c", c)
		x.Dir, x.Env = e.dir, e.vars
		b, err := x.CombinedOutput()
		if ee, ok := err.(*exec.ExitError); ok {
			return string(b), ee.ExitCode()
		}
		return string(b), 0
	}
	want := `in sub for a "b" $c`
	if out, code := go1(cmd + "\npwd"); code != 0 || strings.Count(out, want) != 2 || !strings.HasSuffix(strings.TrimSpace(out), "sub") {
		t.Fatalf("exit %d\n%s\n%s", code, cmd, out)
	}
	if _, code := go1(cmd); code != 5 {
		t.Fatalf("exit code %d, want 5", code)
	}
	// Now with a hold shorter than the build.
	id := regexp.MustCompile(`--ticket (\w+)`).FindStringSubmatch(cmd)[1]
	file := config.Path("tickets", id+".json")
	b, _ := os.ReadFile(file)
	os.WriteFile(file, bytes.Replace(b, []byte(`"hold_seconds": 570`), []byte(`"hold_seconds": 1`), 1), 0o600)
	out, code := go1(cmd)
	m := regexp.MustCompile(`(?m)^  (".*" wait \d+)$`).FindStringSubmatch(out)
	if code != 75 || m == nil {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if out, code = go1(m[1]); code != 5 || !strings.Contains(out, want) {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

func TestHookToResultInPowerShell(t *testing.T) {
	if os.Getenv("PAPERCRANE_EMULATED") != "" {
		t.Skip("Wine has no real PowerShell")
	}
	ps, err := exec.LookPath("pwsh")
	if err != nil {
		if ps, err = exec.LookPath("powershell"); err != nil {
			t.Skip("needs PowerShell")
		}
	}
	e := setup(t, nil)
	os.MkdirAll(filepath.Join(e.dir, "sub"), 0o755)
	e.must("enable", e.dir)
	ask := func(script string) (string, int) {
		h := hook1(t, e, map[string]any{"tool_name": "PowerShell", "cwd": e.dir, "tool_input": map[string]any{"command": script}})
		if h == nil {
			t.Fatalf("not queued: %s", script)
		}
		cmd := h["updatedInput"].(map[string]any)["command"].(string)
		x := exec.Command(ps, "-NoProfile", "-Command", cmd+"\nWrite-Output \"at $(Split-Path -Leaf $PWD)\"; exit $LASTEXITCODE")
		x.Dir, x.Env = e.dir, e.vars
		b, err := x.CombinedOutput()
		if ee, ok := err.(*exec.ExitError); ok {
			return string(b), ee.ExitCode()
		}
		return string(b), 0
	}
	const tool = "function pytest { param($code) \"ran in $(Split-Path -Leaf $PWD): $env:WHO καλημέρα\"; $global:LASTEXITCODE = $code }; "
	out, code := ask("cd sub; $env:WHO = 'a \"b\"'; " + tool + "pytest 0")
	if code != 0 || !strings.Contains(out, `ran in sub: a "b" καλημέρα`) || !strings.Contains(out, "at sub") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if out, code = ask(tool + "pytest 4"); code != 4 {
		t.Fatalf("exit %d, want 4\n%s", code, out)
	}
	os.WriteFile(filepath.Join(e.dir, "bad.txt"), []byte(longLog(true)), 0o644)
	const cat = "function pytest { Get-Content bad.txt; $global:LASTEXITCODE = 3 }; "
	out, code = ask(cat + "pytest | Select-Object -Last 1")
	if code != 3 || !strings.HasPrefix(out, "Cleaning up part 199") || !strings.Contains(out, "2 test failures") || !strings.Contains(out, "Full log: & ") {
		t.Fatalf("piped: exit %d\n%s", code, out)
	}
}

func copyExe(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestBuildsStepAsideForADemandingApp(t *testing.T) {
	e := setup(t, func(c *config.Config) { c.CPU, c.Demanding.CPU, c.DemandingApps = 4, 1, []string{"bigapp.exe"} })
	change := func(edit func(*config.Config)) {
		t.Helper()
		c, err := config.Load(config.Default(64))
		if err != nil {
			t.Fatal(err)
		}
		edit(&c)
		if err := config.Save(c); err != nil {
			t.Fatal(err)
		}
	}
	if b := e.state().Budget; b.Kind != "normal" || b.CPU != 4 {
		t.Fatalf("got %+v", b)
	}
	app := exec.Command(copyExe(t, "bigapp.exe"), "fake", "60", "1", "0")
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	defer end(app)
	s := e.until("the app to be noticed", func(s server.State) bool { return s.Budget.Kind == "demanding" })
	if s.Budget.CPU != 1 || !s.Budget.Focus || s.Budget.Name != "bigapp" {
		t.Fatalf("got %+v", s.Budget)
	}
	// One small build still runs, but its numbers must not be learned.
	if b, err := e.build("", "1", "1", "1.5", "50", "0").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	if h := e.state().History[0]; !h.Slowed {
		t.Errorf("the job wasn't marked as slowed: %+v", h)
	}
	if _, err := os.Stat(config.Path("learned.json")); err == nil {
		t.Error("a slowed run was used for learning")
	}
	// With 0 cores nothing new starts.
	change(func(c *config.Config) { c.Demanding.CPU = 0 })
	e.until("no more builds", func(s server.State) bool { return s.Budget.Hold })
	c := e.build("", "1", "1", "0.1", "1", "0")
	c.Start()
	e.until("a held job", func(s server.State) bool { return len(s.Active) == 1 && strings.Contains(s.Active[0].Why, "bigapp") })
	// Manual beats the app.
	e.must("mode", "manual")
	if err := c.Wait(); err != nil {
		t.Fatal(err)
	}
	e.must("mode", "auto")
	e.until("stepping aside again", func(s server.State) bool { return s.Budget.Kind == "demanding" })
	change(func(c *config.Config) { c.DemandingApps = nil })
	e.until("the normal budget", func(s server.State) bool { return s.Budget.Kind == "normal" })
}

func TestBudgetChangesGoToTheModeInForce(t *testing.T) {
	e := setup(t, func(c *config.Config) { c.CPU, c.RAMGB = 2, 8 })
	e.must("mode", "manual")
	e.must("budget", "--ram", "5", "--free", "1")
	c := e.state().Config
	if c.RAMGB != 8 || c.MinFreeRAMGB != 0 || c.Manual.RAMGB != 5 || c.Manual.MinFreeRAMGB != 1 {
		t.Fatalf("got %+v", c)
	}
	e.must("mode", "auto")
	if b := e.state().Budget; b.Kind != "normal" || b.RAMGB != 8 {
		t.Fatalf("got %+v", b)
	}
	if out, err := e.cmd("", "mode", "night").CombinedOutput(); err == nil {
		t.Fatalf("an unknown mode was accepted: %s", out)
	}
}

func TestDockerMachineIsCounted(t *testing.T) {
	e := setup(t, nil)
	name := proc.VMs[0]
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	vm := copyExe(t, name)
	start := func(mb string) *exec.Cmd {
		c := exec.Command(vm, "fake", "60", mb, "0")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		return c
	}
	a := start("50")
	defer end(a)
	e.until("the machine", func(s server.State) bool { return s.VMGB > 0.03 })
	c := e.cmd("", "run", "--cpu", "1", "--ram", "1", "--", os.Args[0], "fake", "60", "1", "0", "docker", "x")
	c.Start()
	e.until("a Docker job", func(s server.State) bool { return count(s, server.Running) == 1 && s.Active[0].Docker })
	b := start("300") // the machine grows while the build runs
	defer end(b)
	s := e.until("the growth to show", func(s server.State) bool { return len(s.Active) == 1 && s.Active[0].NowRAMGB > 0.25 })
	if s.VMGB < 0.3 {
		t.Fatalf("machine at %v GB", s.VMGB)
	}
	e.must("cancel", fmt.Sprint(s.Active[0].ID))
	c.Wait()
	if h := e.state().History[0]; h.PeakGB < 0.25 {
		t.Fatalf("got %+v", h)
	}
}

func TestPassedChecksAreNotRepeated(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || os.Getenv("PAPERCRANE_EMULATED") != "" {
		t.Skip("needs bash and git")
	}
	e := setup(t, nil)
	e.must("enable", e.dir)
	sh := func(c string) (string, int) {
		x := exec.Command(bash, "-c", c)
		x.Dir, x.Env = e.dir, e.vars
		b, err := x.CombinedOutput()
		if ee, ok := err.(*exec.ExitError); ok {
			return string(b), ee.ExitCode()
		}
		return string(b), 0
	}
	write := func(n, s string) { os.WriteFile(filepath.Join(e.dir, n), []byte(s), 0o755) }
	// A fake pytest that counts its runs outside the repository.
	runs := filepath.Join(t.TempDir(), "runs")
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "pytest"), []byte("#!/bin/bash\necho x >> '"+runs+"'\necho \"checked $(cat code.txt)\"\n[ \"$(cat code.txt)\" != broken ]\n"), 0o755)
	e.vars = append(e.vars, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	write("code.txt", "one")
	if out, code := sh("git init -q . && git add -A && git -c user.name=t -c user.email=t@t commit -qm x"); code != 0 {
		t.Fatal(out)
	}
	step := func(what, cmd string, ran bool, wantCode int, wantText string) {
		t.Helper()
		before, _ := os.ReadFile(runs)
		h := hook1(t, e, map[string]any{"tool_name": "Bash", "cwd": e.dir, "tool_input": map[string]any{"command": cmd}})
		if h == nil {
			t.Fatalf("%s: not queued", what)
		}
		out, code := sh(h["updatedInput"].(map[string]any)["command"].(string))
		after, _ := os.ReadFile(runs)
		if (len(after) > len(before)) != ran || code != wantCode || !strings.Contains(out, wantText) {
			t.Errorf("%s: ran %v, exit %d\n%s", what, len(after) > len(before), code, out)
		}
	}
	step("first run", "pytest", true, 0, "checked one")
	step("same code", "pytest", false, 0, "checked one")
	step("explains itself", "pytest", false, 0, "PAPERCRANE_FRESH=1")
	step("forced", "PAPERCRANE_FRESH=1 pytest", true, 0, "checked one")
	plain := e.vars
	e.vars = append(slices.Clone(plain), "PAPERCRANE_FRESH=1")
	step("forced by the environment", "pytest", true, 0, "checked one")
	e.vars = append(slices.Clone(plain), "PAPERCRANE_FIRST=1")
	step("first, on the same code", "pytest", false, 0, "checked one")
	e.vars = plain
	step("other arguments", "pytest -x", true, 0, "checked one")
	write("code.txt", "two")
	step("edited code", "pytest", true, 0, "checked two")
	step("edited code again", "pytest", false, 0, "checked two")
	write("code.txt", "broken")
	step("a failure", "pytest", true, 1, "checked broken")
	step("a failure always runs again", "pytest", true, 1, "checked broken")
	step("a failure hidden by a pipe", "pytest | tail -5", true, 0, "checked broken")
	step("still not reused", "pytest | tail -5", true, 0, "checked broken")
	for _, cmd := range []string{"(pytest | tail -5)", "(pytest -q && pytest | tail -5)", "(! pytest)", "! pytest", `(pytest "$HOME" | grep "broken")`} {
		code := 0
		if strings.Contains(cmd, "&&") {
			code = 1
		}
		step("a failure that the shell hides", cmd, true, code, "checked broken")
		step("and that is not reused", cmd, true, code, "checked broken")
	}
	write("code.txt", "one")
	step("back to the first state", "pytest", false, 0, "checked one")
	step("piped pass", "pytest 2>&1 | tail -5", true, 0, "checked one")
	step("piped pass again", "pytest 2>&1 | tail -5", false, 0, "checked one")
	if s := e.state().Saved; s.Count < 4 {
		t.Errorf("saved %+v", s)
	}
}

func TestWaitingJobsSurviveARestart(t *testing.T) {
	e := setup(t, nil)
	e.must("pause")
	c := e.build("", "1", "1", "0.2", "1", "4")
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	c.Start()
	e.until("one waiting", func(s server.State) bool { return count(s, server.Queued) == 1 })
	e.must("stop", "--force")
	time.Sleep(1500 * time.Millisecond)
	e.must("resume")
	err := c.Wait()
	if x, ok := err.(*exec.ExitError); !ok || x.ExitCode() != 4 || !strings.Contains(out.String(), "start 0.2") {
		t.Fatalf("got %v\n%s", err, out.String())
	}
}

// The chat of a job isn't always waiting for it when the service restarts.
func TestWaitingJobsSurviveWithoutTheirCommand(t *testing.T) {
	e := setup(t, nil)
	e.must("pause")
	for _, sub := range []string{"a", "b"} {
		c := e.build(sub, "1", "1", "0.2", "1", "4")
		c.Start()
		e.until("waiting", func(s server.State) bool {
			return slices.ContainsFunc(s.Active, func(j server.Job) bool { return filepath.Base(j.Cwd) == sub })
		})
		c.Process.Kill()
		c.Wait()
	}
	before := e.state().Active
	e.must("bump", fmt.Sprint(before[1].ID))
	e.must("hold", fmt.Sprint(before[0].ID))
	// Somebody asks for a result while the service is away for an update.
	b, _ := os.ReadFile(config.Path("token"))
	q, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/api/shutdown?force=1&keep=1", e.port), nil)
	q.Header.Set("Authorization", "Bearer "+string(b))
	if r, err := http.DefaultClient.Do(q); err != nil || r.StatusCode != 200 {
		t.Fatal(err)
	}
	w := e.cmd("", "wait", fmt.Sprint(before[1].ID))
	var out bytes.Buffer
	w.Stdout, w.Stderr = &out, &out
	w.Start()
	time.Sleep(1500 * time.Millisecond)
	e.must("start")
	s := e.state()
	if len(s.Active) != 2 || len(s.History) != 0 {
		t.Fatalf("got %+v\n%+v", s.Active, s.History)
	}
	for i, j := range s.Active {
		if b := before[i]; j.ID != b.ID || !j.Queued.Equal(b.Queued) || j.Held != (i == 0) || j.Priority != i {
			t.Fatalf("got %+v, want %+v", j, b)
		}
	}
	if _, err := os.Stat(config.Path("waiting.json")); err == nil {
		t.Fatal("the environment of the jobs is still on disk")
	}
	e.must("resume")
	if x, ok := w.Wait().(*exec.ExitError); !ok || x.ExitCode() != 4 {
		t.Fatalf("got %v\n%s", x, out.String())
	}
	e.must("release", fmt.Sprint(before[0].ID))
	e.until("both done", func(s server.State) bool { return len(s.History) == 2 })
	if h := e.state().History; h[0].State != server.Failed || h[1].State != server.Failed {
		t.Fatalf("got %+v", h)
	}
}

func TestPauseOneProject(t *testing.T) {
	e := setup(t, nil)
	for _, p := range []string{"one", "two"} {
		os.MkdirAll(filepath.Join(e.dir, p, ".git"), 0o755)
	}
	if b, err := e.cmd("one", "pause", "--project").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	a, b := e.build("one", "1", "1", "0.1", "1", "0"), e.build("two", "1", "1", "0.1", "1", "0")
	a.Start()
	e.until("one waits", func(s server.State) bool { return count(s, server.Queued) == 1 })
	if out, err := b.CombinedOutput(); err != nil {
		t.Fatalf("the other project waits too: %v\n%s", err, out)
	}
	s := e.until("the reason", func(s server.State) bool { return len(s.Active) == 1 && s.Active[0].Why != "" })
	if j := s.Active[0]; !strings.Contains(j.Why, "project is paused") || !j.Parked || j.Held {
		t.Fatalf("got %+v", j)
	}
	if out := e.must("status"); !strings.Contains(out, "Paused project: one") {
		t.Fatal(out)
	}
	if b, err := e.cmd("one", "pause", "1h", "--project").CombinedOutput(); err == nil || e.state().Config.Paused {
		t.Fatalf("it paused everything\n%s", b)
	}
	e.must("bump", fmt.Sprint(s.Active[0].ID)) // doesn't lift the pause
	time.Sleep(1500 * time.Millisecond)
	if count(e.state(), server.Queued) != 1 {
		t.Fatal("it started in a paused project")
	}
	e.must("resume", "--project", filepath.Join(e.dir, "one"))
	if err := a.Wait(); err != nil {
		t.Fatal(err)
	}
	if out := e.must("week"); !strings.Contains(out, "2 jobs, 0 failed") || !strings.Contains(out, "one") {
		t.Fatal(out)
	}
}

func TestUpdateWaitsForRunningBuilds(t *testing.T) {
	e := setup(t, nil)
	e.must("install")
	c := e.build("", "1", "1", "4", "1", "0")
	c.Start()
	e.until("running", func(s server.State) bool { return count(s, server.Running) == 1 })
	out := e.must("install")
	if err := c.Wait(); err != nil || !strings.Contains(out, "Waiting for 1 running") {
		t.Fatalf("the build was hurt: %v\n%s", err, out)
	}
	s := e.state()
	if s.Config.Paused || len(s.History) != 1 || s.History[0].State != server.Passed {
		t.Fatalf("got %+v", s)
	}
}

// shell runs commands the way Claude Code does: through the hook, then in bash.
type shell struct {
	*env
	bash string
}

func newShell(t *testing.T) *shell {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil || os.Getenv("PAPERCRANE_EMULATED") != "" {
		t.Skip("needs bash and git")
	}
	e := setup(t, nil)
	e.must("enable", e.dir)
	return &shell{e, bash}
}

func (s *shell) raw(cmd string) (string, int) {
	x := exec.Command(s.bash, "-c", cmd)
	x.Dir, x.Env = s.dir, s.vars
	b, err := x.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok {
		return string(b), ee.ExitCode()
	}
	return string(b), 0
}

// hooked returns the command that the hook puts in place of cmd.
func (s *shell) hooked(cmd string, input map[string]any) string {
	s.t.Helper()
	if input == nil {
		input = map[string]any{}
	}
	input["command"] = cmd
	h := hook1(s.t, s.env, map[string]any{"tool_name": "Bash", "cwd": s.dir, "tool_input": input})
	if h == nil {
		s.t.Fatalf("not queued: %s", cmd)
	}
	return h["updatedInput"].(map[string]any)["command"].(string)
}

func (s *shell) run(cmd string) (string, int) {
	s.t.Helper()
	return s.raw(s.hooked(cmd, nil))
}

func (s *shell) write(name, text string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, name), []byte(text), 0o755); err != nil {
		s.t.Fatal(err)
	}
}

var logCommand = regexp.MustCompile(`(?m)^Full log: (".*" log \d+)$`)

func longLog(failing bool) string {
	var b strings.Builder
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&b, "Compiling part %d of the program\n", i)
	}
	if failing {
		b.WriteString("CartTest > adds() FAILED\n    java.lang.AssertionError: expected 3, got 4\n\nCartTest > names() FAILED\n    java.lang.IllegalStateException: no name\n\n")
	}
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&b, "Cleaning up part %d\n", i)
	}
	return b.String()
}

const tool = `make() { cat "$1"; return "$2"; }; `

func TestFailuresAreExplainedBriefly(t *testing.T) {
	s := newShell(t)
	s.write("bad.txt", longLog(true))
	s.write("good.txt", longLog(false))
	s.write("brief.txt", "CartTest > adds() FAILED\n    java.lang.AssertionError\n")

	out, code := s.run(tool + "make bad.txt 3")
	for _, want := range []string{"failed with exit code 3", "2 test failures", "CartTest > names()", "expected 3, got 4", "Cleaning up part 199"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing", want)
		}
	}
	m := logCommand.FindStringSubmatch(out)
	if code != 3 || m == nil || strings.Contains(out, "Compiling part 7 ") || strings.Count(out, "\n") > 50 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if full, _ := s.raw(m[1]); full != longLog(true) {
		t.Errorf("the full log isn't complete: %d of %d bytes", len(full), len(longLog(true)))
	}

	// Success and short output come through untouched.
	if out, code := s.run(tool + "make good.txt 0"); code != 0 || out != longLog(false) {
		t.Errorf("a passing build was changed: exit %d, %d of %d bytes", code, len(out), len(longLog(false)))
	}
	if out, code := s.run(tool + "make brief.txt 1"); code != 1 || out != "CartTest > adds() FAILED\n    java.lang.AssertionError\n" {
		t.Errorf("a short log was changed: exit %d\n%s", code, out)
	}
}

func TestPipesDontHideFailures(t *testing.T) {
	s := newShell(t)
	s.write("bad.txt", longLog(true))
	s.write("good.txt", longLog(false))

	out, code := s.run(tool + "make bad.txt 3 2>&1 | tail -3")
	if code != 0 {
		t.Errorf("the exit code changed to %d", code)
	}
	if !strings.HasPrefix(out, "Cleaning up part 197\nCleaning up part 198\nCleaning up part 199\n") || !strings.Contains(out, "failed with exit code 3") ||
		!strings.Contains(out, "CartTest > adds()") || strings.Contains(out, "part 150") {
		t.Fatalf("got\n%s", out)
	}
	m := logCommand.FindStringSubmatch(out)
	if m == nil {
		t.Fatal("no command for the full log")
	}
	if full, _ := s.raw(m[1]); full != longLog(true) {
		t.Errorf("the full log isn't complete: %d of %d bytes", len(full), len(longLog(true)))
	}
	if h := s.state().History[0]; h.Exit != 0 || h.Hidden != 3 {
		t.Errorf("got exit %d, hidden %d", h.Exit, h.Hidden)
	}
	// Errors that go around the pipe are part of the full log too.
	out, _ = s.run(`make() { echo "it broke badly" >&2; cat bad.txt; return 1; }; make | tail -1`)
	if full, _ := s.raw(logCommand.FindStringSubmatch(out)[1]); !strings.Contains(full, "it broke badly") || !strings.Contains(full, "part 7 ") {
		t.Errorf("the full log misses the errors, %d bytes", len(full))
	}

	if out, code := s.run(tool + "make good.txt 0 | tail -2"); code != 0 || out != "Cleaning up part 198\nCleaning up part 199\n" {
		t.Errorf("a passing build was changed: exit %d\n%s", code, out)
	}
	// Two pipes: only the exit code of the last is known, but the output tells.
	if out, code := s.run(tool + "make bad.txt 3 | tail -1; make good.txt 0 | tail -1"); code != 0 || !strings.Contains(out, "2 test failures") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if h := s.state().History[0]; h.State != server.Passed || !h.Suspect {
		t.Errorf("got %+v", h)
	}
	// Failures that only stand in a file it printed.
	if out, _ := s.run(tool + "make good.txt 0 | tail -1; cat bad.txt | tail -400"); strings.Contains(out, "papercrane:") {
		t.Errorf("a passing build was called into question:\n%s", out)
	}
	if out, _ := s.run("trap 'echo bye' EXIT; " + tool + "make good.txt 2 | tail -1"); !strings.Contains(out, "failed with exit code 2") || !strings.Contains(out, "bye") {
		t.Errorf("with a trap of its own:\n%s", out)
	}
	if out, _ := s.run("trap '\necho bye\n' EXIT; " + tool + "make good.txt 2 | tail -1"); !strings.Contains(out, "failed with exit code 2") {
		t.Errorf("with a trap over several lines:\n%s", out)
	}
	// A filter that shows none of what went wrong.
	s.write("odd.txt", longLog(false)+"the linker exploded\n")
	if out, _ := s.run(tool + "make odd.txt 2 | grep 'part 7 '"); !strings.Contains(out, "failed with exit code 2") || !strings.Contains(out, "the linker exploded") {
		t.Errorf("the end of the log is missing:\n%s", out)
	}
	if out, _ := s.run(tool + "make bad.txt 3 | cut -c1-20 | tail -300"); !strings.Contains(out, "2 test failures") {
		t.Errorf("shortened lines aren't new failures:\n%s", out)
	}
	// Here only the filter fails: it found nothing.
	if out, code := s.run(tool + "make good.txt 0 | grep nonsense"); code != 1 || out != "" {
		t.Errorf("exit %d\n%s", code, out)
	}
	if out, code := s.run("set -o pipefail; " + tool + "make bad.txt 3 | tail -1"); code != 3 || !strings.Contains(out, "2 test failures") {
		t.Errorf("pipefail: exit %d\n%s", code, out)
	}
}

func TestLiveOutputEndsWithTheFailures(t *testing.T) {
	s := newShell(t)
	s.write("bad.txt", longLog(true))
	out, code := s.raw(s.hooked(tool+"make bad.txt 1", map[string]any{"run_in_background": true}))
	rest, ok := strings.CutPrefix(out, longLog(true))
	if !ok || code != 1 || !strings.Contains(rest, "2 test failures") || !strings.Contains(rest, "expected 3, got 4") || strings.Contains(rest, "Cleaning up") {
		t.Fatalf("exit %d, whole log first: %v\n%s", code, ok, rest)
	}
}

func TestWaitExplainsAFailure(t *testing.T) {
	s := newShell(t)
	s.write("bad.txt", longLog(true))
	cmd := s.hooked(tool+"make bad.txt 4; sleep 3; make /dev/null 4", nil)
	file := config.Path("tickets", regexp.MustCompile(`--ticket (\w+)`).FindStringSubmatch(cmd)[1]+".json")
	b, _ := os.ReadFile(file)
	os.WriteFile(file, bytes.Replace(b, []byte(`"hold_seconds": 570`), []byte(`"hold_seconds": 2`), 1), 0o600)
	out, code := s.raw(cmd)
	m := regexp.MustCompile(`(?m)^  (".*" wait \d+)$`).FindStringSubmatch(out)
	if code != 75 || m == nil || !strings.Contains(out, "Cleaning up part 199") || strings.Contains(out, "Cleaning up part 1\n") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if out, code = s.raw(m[1]); code != 4 || !strings.Contains(out, "2 test failures") || !logCommand.MatchString(out) || strings.Contains(out, "Compiling part 7 ") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

func TestJobsAreNamedAfterWhatTheyRun(t *testing.T) {
	s := newShell(t)
	s.write("AGENTS.md", "- Plane project: SHOP\n- Test command: `bash run_tests.sh`\n")
	s.write("run_tests.sh", "true\n")
	if o, code := s.raw("git init -q -b shop-14-add-cart ."); code != 0 {
		t.Fatal(o)
	}
	const edit = "cat > a.txt <<'E'\nnpm run build\nE\n"
	s.run(edit + "bash run_tests.sh 2>&1 | tail -5")
	j := s.state().History[0]
	if j.Name() != "SHOP-14: full tests" || !strings.HasPrefix(j.Command, edit) {
		t.Errorf("got %q for %q", j.Name(), j.Command)
	}
	s.must("pause")
	c := exec.Command(s.bash, "-c", s.hooked(edit+"bash run_tests.sh one", nil))
	c.Dir, c.Env = s.dir, s.vars
	c.Start()
	s.until("a waiting job", func(st server.State) bool { return count(st, server.Queued) == 1 })
	if o := s.must("status"); !strings.Contains(o, "SHOP-14: tests one") || strings.Contains(o, "a.txt") {
		t.Errorf("status shows\n%s", o)
	}
	if o := s.must("status", "--full"); !strings.Contains(o, "cat > a.txt") {
		t.Errorf("status --full shows\n%s", o)
	}
	s.must("resume")
	c.Wait()
	// Without a name from the hook, the command itself is shown.
	if b, err := s.build("", "1", "1", "0", "1", "0").CombinedOutput(); err != nil {
		t.Fatalf("%s", b)
	}
	if j := s.state().History[0]; j.Name() != "SHOP-14: "+j.Command {
		t.Errorf("got %q", j.Name())
	}
}

func TestFlakyChecksAreSpotted(t *testing.T) {
	s := newShell(t)
	// A fake pytest whose result is decided outside the repository.
	out := t.TempDir()
	runs, result := filepath.Join(out, "runs"), filepath.Join(out, "result")
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "pytest"), []byte(`#!/bin/bash
echo x >> '`+runs+`'
date +%N > timings.out
[ "$(cat '`+result+`')" = 0 ] || echo "FAILED tests/test_a.py::$(cat code.txt) - boom"
echo finished
exit "$(cat '`+result+`')"
`), 0o755)
	s.vars = append(s.vars, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	s.write("code.txt", "test_one")
	s.write(".gitignore", "*.out\n")
	s.write("run_tests.sh", "[ \"$1\" = build ] && touch app.out\npytest\n")
	s.write("AGENTS.md", "- Test command: `bash run_tests.sh`\n")
	if o, code := s.raw("git init -q . && git add -A && git -c user.name=t -c user.email=t@t commit -qm x"); code != 0 {
		t.Fatal(o)
	}
	const flaky, clean = true, false
	step := func(what, cmd, exit string, wantCode int, wantFlaky bool) string {
		t.Helper()
		os.WriteFile(result, []byte(exit), 0o644)
		before, _ := os.ReadFile(runs)
		o, code := s.run(cmd)
		after, _ := os.ReadFile(runs)
		if len(after) <= len(before) {
			t.Errorf("%s: it didn't run", what)
		}
		if code != wantCode || strings.Contains(o, "flaky") != wantFlaky {
			t.Errorf("%s: exit %d\n%s", what, code, o)
		}
		return o
	}
	step("a failure", "pytest", "1", 1, clean)
	o := step("then a pass", "pytest", "0", 0, flaky)
	if !strings.Contains(o, "test_one") || !strings.Contains(o, "job 1") || strings.Count(o, "\n") != 2 {
		t.Errorf("one line should name the test and the failed job:\n%s", o)
	}
	step("a pass that is in doubt isn't reused", "pytest", "0", 0, flaky)
	if f := s.state().Flaky; len(f) != 1 || len(f[0].Tests) != 1 || f[0].Tests[0] != "tests/test_a.py::test_one" || f[0].Count != 1 {
		t.Errorf("got %+v", f)
	}
	if f := s.state().Flaky; f[0].Check != "pytest" {
		t.Errorf("got %+v", f)
	}
	if o := s.must("status"); !strings.Contains(o, "Flaky") || !strings.Contains(o, "test_one") {
		t.Errorf("status doesn't show it:\n%s", o)
	}

	s.write("code.txt", "test_two")
	step("a failure on new code", "pytest", "1", 1, clean)
	s.write("code.txt", "test_three")
	step("fixed by an edit", "pytest", "0", 0, clean)
	step("a failure hidden by a pipe", "PAPERCRANE_FRESH=1 pytest | tail -1", "1", 0, clean)
	step("the older pass no longer counts", "pytest", "0", 0, flaky)

	// The project's own test command always runs, and is watched too.
	s.write("code.txt", "test_four")
	step("own command", "bash run_tests.sh", "1", 1, clean)
	step("another check on the same code", "bash run_tests.sh other", "0", 0, clean)
	step("one that builds something", "bash run_tests.sh build", "0", 0, clean)
	step("own command, after a build", "bash run_tests.sh", "0", 0, clean)
	step("own command fails again", "bash run_tests.sh", "1", 1, clean)
	step("another check on the same code", "bash run_tests.sh more", "0", 0, clean)
	step("own command, piped", "bash run_tests.sh 2>&1 | tail -5", "0", 0, flaky)
	s.write("code.txt", "test_head")
	if o := step("the tool may only have failed because of head", "pytest | head -5", "1", 0, clean); !strings.Contains(o, "returned 1") {
		t.Errorf("not a word about the exit code:\n%s", o)
	}
	step("so a pass isn't flaky", "pytest", "0", 0, clean)
	step("stopped by a time limit", "timeout 9 pytest", "124", 124, clean)
	step("so this isn't flaky either", "timeout 9 pytest", "0", 0, clean)
	s.write("code.txt", "test_chain")
	step("a hidden failure early in a chain", "pytest | tail -1 && npm() { :; }; npm test", "1", 0, clean)
	step("in a chain, the second time", "pytest | tail -1 && npm() { :; }; npm test", "1", 0, clean)
	s.write("code.txt", "test_five")
	step("exit code 2 means it couldn't start", "bash run_tests.sh", "2", 2, clean)
	step("so this is no surprise", "bash run_tests.sh", "0", 0, clean)
	step("a pass is never reused", "bash run_tests.sh", "0", 0, clean)
	step("a failure after a pass proves nothing yet", "bash run_tests.sh", "1", 1, clean)
	step("other arguments", "bash run_tests.sh -x", "0", 0, clean)
	step("other variables", "CI=1 bash run_tests.sh", "0", 0, clean)
	step("a filter's exit code", "bash run_tests.sh | grep nonsense", "0", 1, clean)
	step("the same again", "bash run_tests.sh", "0", 0, flaky)
}

// The same without bash, so that it also runs on Windows alone.
func TestReportsAndFlakyChecksWithoutAShell(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	e := setup(t, nil)
	if b, err := exec.Command("git", "init", "-q", e.dir).CombinedOutput(); err != nil {
		t.Fatalf("%s", b)
	}
	os.WriteFile(filepath.Join(e.dir, "AGENTS.md"), []byte("- Plane project: SHOP\n"), 0o644)
	for _, a := range [][]string{{"checkout", "-q", "-b", "shop-7-pay"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}} {
		if b, err := exec.Command("git", append([]string{"-C", e.dir}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", a, b)
		}
	}
	log := filepath.Join(t.TempDir(), "log.txt")
	os.WriteFile(log, []byte(strings.ReplaceAll(longLog(true), "\n", "\r\n")), 0o644)
	e.vars = append(e.vars, "FAKE_LOG="+log)
	do := func(code string) (string, int) {
		id := "0123456789a" + code
		if err := client.SaveTicket(id, client.Ticket{Command: "fake " + code, Argv: []string{os.Args[0], "fake", "0", "1", code}, Shell: "argv",
			Rule: "manual", Title: "fake tests", Check: "fake", CPU: 1, RAMGB: 1, HoldSecond: 570}); err != nil {
			t.Fatal(err)
		}
		b, err := e.cmd("", "run", "--ticket", id).CombinedOutput()
		if x, ok := err.(*exec.ExitError); ok {
			return string(b), x.ExitCode()
		}
		return string(b), 0
	}
	out, code := do("5")
	m := regexp.MustCompile(`(?m)^Full log: "(.*)" log (\d+)$`).FindStringSubmatch(out)
	if code != 5 || m == nil || !strings.Contains(out, "2 test failures") || !strings.Contains(out, "expected 3, got 4") || strings.Contains(out, "Compiling part 7 ") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if full := e.must("log", m[2]); strings.Count(full, "\r\n") != strings.Count(longLog(true), "\n") {
		t.Errorf("the full log isn't complete, %d bytes", len(full))
	}
	if out, code = do("0"); code != 0 || !strings.Contains(out, "Compiling part 7 ") || !strings.Contains(out, "it failed as job 1 on the same code, so CartTest > adds(), CartTest > names() may be flaky") {
		t.Errorf("exit %d\n%s", code, out)
	}
	st := e.state()
	if len(st.Flaky) != 1 || st.Flaky[0].Check != "fake tests" || st.History[0].Name() != "SHOP-7: fake tests" {
		t.Errorf("got %+v and %q", st.Flaky, st.History[0].Name())
	}
}

// The queue must run any command exactly as bash would.
func TestOddCommandsRunAsInBash(t *testing.T) {
	s := newShell(t)
	s.write("out.txt", "one\ntwo\nthree\n")
	for _, cmd := range []string{
		"make; cat > notes.md <<EOF\nhi\n  EOF",
		"set -x; make | tail -1",
		"set -euo pipefail; make | tail -1; echo no",
		"trap 'echo bye' EXIT; make | tail -2",
		"make | tail -1; echo \"${PIPESTATUS[0]} ${#PIPESTATUS[@]}\"",
		"make |& grep t | sort -r # a comment",
		"(cd . && make) | tail -1 || echo failed",
		"make | \\\n tail -2",
		"if make | tail -1; then exit 4; fi",
		"make 'a | tail'; exit 6",
		"trap 'echo bye' EXIT; make \\",
	} {
		full := "make() { cat out.txt; echo oops >&2; return 3; }; " + cmd
		out, code := s.run(full)
		notes, _ := os.ReadFile(filepath.Join(s.dir, "notes.md"))
		os.WriteFile(filepath.Join(s.dir, "plain.sh"), []byte(full), 0o644)
		want, wantCode := s.raw("bash plain.sh")
		wantNotes, _ := os.ReadFile(filepath.Join(s.dir, "notes.md"))
		// Only the name of the script and papercrane's own words may differ.
		clean := func(o string) string {
			o, _, _ = strings.Cut(o, "\npapercrane: ")
			o = regexp.MustCompile(`\S+\.sh: line`).ReplaceAllString(o, "line")
			if strings.Contains(cmd, "set -x") { // both sides of a pipe trace at once
				l := strings.Split(o, "\n")
				slices.Sort(l)
				o = strings.Join(l, "\n")
			}
			return o
		}
		if code != wantCode || clean(out) != clean(want) || string(notes) != string(wantNotes) {
			t.Errorf("%s\n got %d %q %q\nwant %d %q %q", cmd, code, clean(out), notes, wantCode, clean(want), wantNotes)
		}
	}
}

func TestQuietRunHasThePCToItself(t *testing.T) {
	e := setup(t, nil)
	first := e.build("a", "1", "1", "3", "1", "0")
	first.Start()
	e.until("the first build", func(s server.State) bool { return count(s, server.Running) == 1 })
	var out bytes.Buffer
	quiet := e.cmd("b", "run", "--quiet", "--", os.Args[0], "fake", "3", "1", "0")
	quiet.Stdout, quiet.Stderr = &out, &out
	quiet.Start()
	e.until("the measurement in the queue", func(s server.State) bool { return len(s.Active) == 2 })
	later := e.build("c", "1", "1", "0.1", "1", "0")
	later.Start()
	e.until("the last build in the queue", func(s server.State) bool { return len(s.Active) == 3 })
	for _, c := range []*exec.Cmd{first, quiet, later} {
		if err := c.Wait(); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
	}
	h := e.state().History
	slices.SortFunc(h, func(a, b server.Job) int { return a.ID - b.ID })
	if len(h) != 3 || !h[1].Quiet || h[1].Started.Before(h[0].Ended) || h[2].Started.Before(h[1].Ended) {
		t.Fatalf("got %+v", h)
	}
	if !strings.Contains(out.String(), "This ran alone.") {
		t.Errorf("no word on how quiet it was:\n%s", out.String())
	}
}

func TestDoctorSaysWhatIsMissing(t *testing.T) {
	e := setup(t, nil)
	out, err := e.cmd("", "doctor").CombinedOutput()
	if err == nil || strings.Count(string(out), "FIX") != 3 || !strings.Contains(string(out), "3 to fix") {
		t.Fatalf("not installed, no hook and no project should be found: %v\n%s", err, out)
	}
	e.must("install")
	e.must("enable", "--all")
	// Another program has the port.
	e.down()
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", e.port))
	if err != nil {
		t.Fatal(err)
	}
	other := &http.Server{Handler: http.NotFoundHandler()}
	go other.Serve(l)
	if out, err := e.cmd("", "doctor").CombinedOutput(); err == nil || !strings.Contains(string(out), "used by another program") {
		t.Fatalf("got %v\n%s", err, out)
	}
	other.Close()
	e.must("start")
	e.must("pause", "90")
	if out := e.must("doctor"); strings.Contains(out, "FIX") || !strings.Contains(out, "paused until") {
		t.Fatalf("got %s", out)
	}
	p := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "settings.json")
	b, _ := os.ReadFile(p)
	os.WriteFile(p, []byte(strings.Replace(string(b), "{", `{"disableAllHooks": true,`, 1)), 0o600)
	if out, err := e.cmd("", "doctor").CombinedOutput(); err == nil || !strings.Contains(string(out), "all hooks turned off") {
		t.Fatalf("got %v\n%s", err, out)
	}
}

func TestPauseForAWhile(t *testing.T) {
	e := setup(t, nil)
	for _, bad := range []string{"soon", "0", "-5", "25h"} {
		if e.cmd("", "pause", bad).Run() == nil {
			t.Error("accepted", bad)
		}
	}
	if e.state().Config.Paused {
		t.Fatal("a wrong time paused the queue")
	}
	if out := e.must("pause", "1h30m"); !strings.Contains(out, "Paused until ") {
		t.Fatal(out)
	}
	if left := time.Until(e.state().Config.PausedUntil); left < 89*time.Minute || left > 90*time.Minute {
		t.Fatal("paused for", left)
	}
	// An update keeps the time.
	e.must("install")
	if c := e.state().Config; !c.Paused || time.Until(c.PausedUntil) < 85*time.Minute || time.Until(c.PausedUntil) > 91*time.Minute {
		t.Fatalf("after an update: %v %v", c.Paused, c.PausedUntil)
	}
	// A resume while an update waits for builds is not undone.
	e.must("resume")
	long := e.build("long", "1", "1", "6", "1", "0")
	long.Start()
	e.until("running", func(s server.State) bool { return count(s, server.Running) == 1 })
	e.must("pause", "1h")
	update := e.cmd("", "install")
	update.Start()
	e.until("the update's own pause", func(s server.State) bool { return time.Until(s.Config.PausedUntil) > 2*time.Hour })
	e.must("resume")
	if err := update.Wait(); err != nil || long.Wait() != nil {
		t.Fatal("the update failed", err)
	}
	if e.state().Config.Paused {
		t.Fatal("the update undid the resume")
	}
	e.must("pause", "1h")
	c := e.build("", "1", "1", "0", "1", "0")
	c.Start()
	e.until("the reason", func(s server.State) bool {
		return len(s.Active) == 1 && strings.Contains(s.Active[0].Why, "paused until")
	})
	// Its end comes while nobody looks.
	cfg, _ := config.Load(config.Default(16))
	cfg.PausedUntil = time.Now().Add(-time.Second)
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if err := c.Wait(); err != nil {
		t.Fatal(err)
	}
	e.must("pause", "1h")
	e.must("pause")
	if c := e.state().Config; !c.Paused || !c.PausedUntil.IsZero() {
		t.Fatal("a pause without a time still ends by itself")
	}
}

func TestJobsNameTheirChat(t *testing.T) {
	s := newShell(t)
	chat := filepath.Join(t.TempDir(), "s1.jsonl")
	os.WriteFile(chat, []byte(`{"type":"custom-title","customTitle":"Coupons","sessionId":"s1"}`+"\n"), 0o600)
	s.write("log.txt", "fine\n")
	h := hook1(t, s.env, map[string]any{"tool_name": "Bash", "cwd": s.dir, "session_id": "s1", "transcript_path": chat,
		"tool_input": map[string]any{"command": tool + "make log.txt 0"}})
	if h == nil {
		t.Fatal("not queued")
	}
	s.raw(h["updatedInput"].(map[string]any)["command"].(string))
	if h := s.state().History; len(h) == 0 || h[0].Chat != "Coupons" {
		t.Fatalf("got %+v", h)
	}
	// A chat can also queue something itself.
	dir := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", "x")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "s2.jsonl"), []byte(`{"type":"ai-title","aiTitle":"Prices"}`+"\n"), 0o600)
	for id, want := range map[string]string{"s2": "Prices", "": ""} {
		c := s.build("", "1", "1", "0", "1", "0")
		c.Env = append(c.Env, "CLAUDE_CODE_SESSION_ID="+id)
		if o, err := c.CombinedOutput(); err != nil {
			t.Fatal(err, string(o))
		}
		if h := s.state().History[0]; h.Chat != want || h.Session != id {
			t.Fatalf("got %q from session %q, want %q", h.Chat, h.Session, want)
		}
	}
}
