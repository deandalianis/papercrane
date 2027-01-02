// Command papercrane queues heavy builds and tests so parallel Claude Code agents
// don't fight over one PC.
package main

import (
	"bufio"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/deandalianis/papercrane/internal/client"
	"github.com/deandalianis/papercrane/internal/config"
	"github.com/deandalianis/papercrane/internal/hook"
	"github.com/deandalianis/papercrane/internal/proc"
	"github.com/deandalianis/papercrane/internal/server"
	"github.com/deandalianis/papercrane/internal/snap"
	"github.com/deandalianis/papercrane/internal/startup"
)

const usage = `papercrane queues heavy builds and tests so they don't fight over your PC.

Set up
  setup [--yes]           do all of it, step by step (--yes takes every suggestion;
                          --no-path and --no-page leave out PATH and the page)
  install [--path]        copy papercrane in place and add the Claude Code hook
                          (--path also adds it to your user PATH)
  uninstall               remove the hook and the shortcuts
  startup [on|off]        start the service when you sign in to Windows
  enable [folder|--all]   manage a project (default: this folder) or all of them
  disable [folder|--all]  stop managing it

Use
  ui                      open the status page
  status [--full]         show the queue here (--full adds whole commands)
  budget [--cpu N] [--ram N] [--free N]
                          show or change the overall CPU cores, RAM in GB, and
                          RAM to always leave free
  mode [auto|manual]      auto gives builds less beside a demanding app, more while you are away
  pause [1h] | resume     pause builds where they are, for a while or until you resume;
                          no work is lost, and some finish instead (see docs/queue.md)
  pause --drain [1h]      let running builds finish, and start no new ones
  pause [--drain] --project [folder]
  resume --project [folder]
                          the same for one project (default: this folder)
  week                    what builds did in the last seven days
  bump N                  run job N next
  hold N | release N      keep a waiting job from starting, or let it go
  cancel N                stop job N and everything it started
  log N                   print a job's log
  wait N                  wait for a job and print its result
  run [--quiet] -- command args
                          queue a command yourself; --quiet is for one that measures
                          performance: it runs alone, while you are away. With
                          PAPERCRANE_FIRST=1 in the environment it goes ahead of
                          other waiting jobs
  agent check             see whether Strata, a local model server, can run agents
  agent run --brief FILE --test "command" [--worktree DIR] [--allow "command"]...
            [--fetch DOMAIN]... [--effort low|medium|high|max] [--minutes N]
                          have an agent on Strata do a piece of coding
  doctor                  check the setup and say how to fix it
  selftest                check that limits and measuring work on this PC
  check "command"         show what papercrane would do with a command

Service
  start | stop [--force]  the service starts by itself when it is needed
`

func main() { os.Exit(run(os.Args[1:])) }

func fail(err error) int {
	fmt.Fprintln(os.Stderr, "papercrane:", err)
	return 1
}

func run(args []string) int {
	if len(args) == 0 {
		if proc.OwnWindow() { // opened from Explorer
			code := guided(nil)
			fmt.Print("\nPress Enter to close this window.")
			bufio.NewReader(os.Stdin).ReadString('\n')
			return code
		}
		fmt.Print(usage)
		return 0
	}
	name, args := args[0], args[1:]
	switch name {
	case "help", "-h", "--help":
		fmt.Print(usage)
	case "version", "--version":
		fmt.Println("papercrane", server.Version)
	case "_exec":
		return gate(args)
	case "agent":
		return agentCommand(args)
	case "_agent":
		return agentJob(args)
	case "_spin":
		return spin()
	case "selftest":
		return selftest()
	case "doctor":
		return doctor()
	case "serve":
		if err := server.Serve(client.Exe()); err != nil {
			return fail(err)
		}
	case "hook":
		hook.Handle(os.Stdin, os.Stdout, func() error { _, err := client.Connect(true); return err })
	case "run":
		return queue(args)
	case "check":
		return check(args)
	case "setup":
		return guided(args)
	case "startup":
		return startupCommand(args)
	case "install":
		return install(args)
	case "uninstall":
		backup, err := hook.Edit(hook.UserSettings(), "")
		if err != nil {
			return fail(err)
		}
		server.Forget()
		fmt.Println("Removed the hook from", hook.UserSettings())
		if backup != "" {
			fmt.Println("Backup:", backup)
		}
		if err := startup.Remove(); err != nil {
			fmt.Println("A shortcut is still in the Start menu:", err)
		}
		fmt.Println("Settings and logs are still in", config.Home())
	case "wait":
		f := flag.NewFlagSet("wait", flag.ExitOnError)
		hold := f.Int("hold", 110, "seconds to wait before giving up for now; 0 waits until the end")
		if len(args) == 0 {
			return fail(fmt.Errorf("which job? For example: papercrane wait 12"))
		}
		id, err := strconv.Atoi(args[0])
		if err != nil {
			return fail(fmt.Errorf("%q isn't a job number", args[0]))
		}
		f.Parse(args[1:])
		return client.Wait(id, *hold)
	case "stop":
		c, err := client.Connect(false)
		if err != nil {
			fmt.Println("The service isn't running.")
			return 0
		}
		q := ""
		if len(args) > 0 && args[0] == "--force" {
			q = "?force=1"
		}
		if err := c.Call("POST", "/api/shutdown"+q, nil, nil); err != nil {
			return fail(err)
		}
		fmt.Println("Stopped.")
	default:
		return control(name, args)
	}
	return 0
}

// gate waits until the service has put this process in its job group, then
// becomes the build.
func gate(args []string) int {
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if strings.TrimSpace(line) != "go" || len(args) < 2 {
		return 125
	}
	file, args := args[0], args[1:]
	var before *snap.Snapshot
	if file != "-" {
		before = snap.Scan(".")
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	code := client.ExitCode(cmd.Run())
	if before != nil {
		after := snap.Scan(".")
		config.WriteJSON(file, server.Status{Before: before.Key(), After: after.Key(), Run: snap.Compare(before, after)})
	}
	return code
}

func queue(args []string) int {
	f := flag.NewFlagSet("run", flag.ExitOnError)
	ticket := f.String("ticket", "", "a command prepared by the hook")
	cpu := f.Float64("cpu", 0, "CPU cores it needs")
	ram := f.Float64("ram", 0, "RAM it needs, in GB")
	quiet := f.Bool("quiet", false, "it measures performance: run it alone, while nobody uses the PC")
	f.Parse(args)
	first, fresh, alone := client.TakeOptions()
	if *ticket != "" {
		t, err := client.LoadTicket(*ticket)
		if err != nil {
			return fail(err)
		}
		t.First = t.First || first
		t.Reuse = t.Reuse && !fresh
		if alone { // an old result, or one of another folder, says nothing
			t.Quiet, t.Share, t.Reuse, t.Check = true, false, false, ""
		}
		return client.Run(t)
	}
	if f.NArg() == 0 {
		return fail(fmt.Errorf("nothing to run. For example: papercrane run -- gradlew build"))
	}
	*quiet = *quiet || alone
	// It never shows an old result, so there is nothing to do for fresh.
	t := client.Ticket{Command: strings.Join(f.Args(), " "), Argv: f.Args(), Shell: "argv", Rule: "manual", CPU: *cpu, RAMGB: *ram, First: first, Quiet: *quiet}
	t.Session, t.Chat = hook.Chat()
	cwd, _ := os.Getwd()
	cfg, _ := config.Load(config.Default(16))
	if r, _, err := client.Classify(cfg, cwd, t.Command, "bash", *quiet); err == nil && r.Heavy {
		t.Quiet, t.Limit = r.Quiet, r.Limit
		t.Rule, t.Env, t.Share, t.Check = r.Rule, r.Env, r.Share, r.Check
		t.Title = r.Title
		if t.CPU == 0 {
			t.CPU = r.CPU
		}
		if t.RAMGB == 0 {
			t.RAMGB = r.RAMGB
		}
	}
	return client.Run(t)
}

func check(args []string) int {
	if len(args) == 0 {
		return fail(fmt.Errorf(`give it a command. For example: papercrane check "npm run build"`))
	}
	cwd, _ := os.Getwd()
	cfg, err := config.Load(config.Default(16))
	if err != nil {
		return fail(err)
	}
	for _, sh := range []string{"bash", "powershell"} {
		r, p, err := client.Classify(cfg, cwd, strings.Join(args, " "), sh, false)
		if err != nil {
			return fail(err)
		}
		if sh == "bash" {
			fmt.Printf("Project: %s (managed: %v)\n", p.Name, cfg.Enabled(p))
		}
		if r.Heavy {
			fmt.Printf("%-11s queued, %s, asks for %g cores and %g GB until measured\n", sh+":", r.Reason, r.CPU, r.RAMGB)
		} else {
			fmt.Printf("%-11s runs straight away, %s\n", sh+":", r.Reason)
		}
	}
	return 0
}

func install(args []string) int {
	if code := place(len(args) > 0 && args[0] == "--path"); code != 0 {
		return code
	}
	cfg, _ := config.Load(config.Default(16))
	if !cfg.AllProjects && len(cfg.Projects) == 0 {
		fmt.Println("No project is managed until you turn one on:\n  papercrane enable <project folder>\nThen restart the Claude Code sessions in that project.")
	}
	return 0
}

// startNew starts the installed program. A build that came in during the update
// may have started the old one again, so that one is replaced.
func startNew(dst string) error {
	for range 3 {
		if exec.Command(dst, "start").Run() != nil {
			break
		}
		c, err := client.Connect(false)
		if err != nil {
			break
		}
		v := ""
		if err := c.Call("GET", "/healthz", nil, &v); err == nil && v == "papercrane "+server.Version {
			return nil
		}
		var s server.State
		if err := c.Call("GET", "/api/state", nil, &s); err != nil || slices.ContainsFunc(s.Active, func(j server.Job) bool { return j.State == server.Running }) {
			return fmt.Errorf("the new program is in place, but the old one is still running builds; when they are done, run: papercrane stop, then: papercrane start")
		}
		c.Call("POST", "/api/shutdown?force=1&keep=1", nil, nil)
		time.Sleep(2 * time.Second)
	}
	return fmt.Errorf("the service didn't start; try: %s start", dst)
}

// place copies the program, adds the hook and starts the service.
func place(path bool) int {
	src, dst := client.Exe(), config.Program()
	resume := func() {}
	if c, err := client.Connect(false); err == nil {
		if resume, err = drain(c); err != nil {
			return fail(err)
		}
	}
	defer func() { resume() }()
	if !config.Same(src, dst) {
		b, err := os.ReadFile(src)
		if err != nil {
			return fail(err)
		}
		old, _ := filepath.Glob(dst + ".old*")
		for _, f := range old {
			os.Remove(f) // fails for copies that are still in use, which is fine
		}
		os.Rename(dst, dst+".old"+strconv.FormatInt(time.Now().Unix(), 36)) // Windows can't overwrite a program in use
		if err := config.WriteFile(dst, b); err != nil {
			return fail(err)
		}
		if err := os.Chmod(dst, 0o755); err != nil {
			return fail(err)
		}
	}
	backup, err := hook.Edit(hook.UserSettings(), dst)
	if err != nil {
		return fail(err)
	}
	fmt.Println("Installed:", dst)
	fmt.Println("Hook added to:", hook.UserSettings())
	if backup != "" {
		fmt.Println("Backup of your old settings:", backup)
	}
	if path {
		if err := addToPath(filepath.Dir(dst)); err != nil {
			fmt.Println("Your PATH wasn't changed:", err)
		} else {
			fmt.Println("Added to your user PATH. Open a new terminal to use it.")
		}
	}
	if err := startNew(dst); err != nil {
		fmt.Println(err)
	}
	cfg, _ := config.Load(config.Default(float64(proc.ReadSystem().TotalRAM) / proc.GB))
	fmt.Printf("\nOverall budget: %g of %d CPU cores, %g GB RAM.\n", cfg.CPU, runtime.NumCPU(), cfg.RAMGB)
	return 0
}

// drain lets running builds finish, then stops the service for an update. The
// returned function starts the queue again.
func drain(c *client.Client) (func(), error) {
	var s server.State
	if err := c.Call("GET", "/api/state", nil, &s); err != nil {
		return nil, err
	}
	resume := func() {}
	if ends := s.Config.PausedUntil; !s.Config.Paused || s.Config.Frozen || !ends.IsZero() {
		if !s.Config.Paused {
			ends = time.Time{}
		}
		// A pause of our own, also in place of one that could end in the middle of
		// this or in which running builds would never finish. It has an end, in case
		// nobody is left to lift it.
		was := s.Config
		var mine config.Config
		if err := c.Call("POST", "/api/settings", map[string]any{"paused": true, "pause_minutes": 24 * 60}, &mine); err != nil {
			return nil, err
		}
		s.Config = mine
		resume = func() {
			if !s.Config.Paused || !s.Config.PausedUntil.Equal(mine.PausedUntil) {
				return // the user resumed or paused meanwhile
			}
			back := map[string]any{"paused": false}
			if left := time.Until(ends); left > 0 {
				back = map[string]any{"paused": true, "pause_minutes": int(math.Ceil(left.Minutes())), "freeze": was.Frozen}
			} else if was.Paused && ends.IsZero() {
				back = map[string]any{"paused": true, "freeze": was.Frozen}
			}
			if n, err := client.Connect(true); err != nil || n.Call("POST", "/api/settings", back, nil) != nil {
				fmt.Println("The queue is still paused. Start it with: papercrane resume")
			}
		}
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	told := -1
	for {
		var now server.State
		if err := c.Call("GET", "/api/state", nil, &now); err != nil {
			resume()
			return nil, err
		}
		s = now
		n := 0
		for _, j := range s.Active {
			if j.State == server.Running {
				n++
			}
		}
		if n == 0 {
			break
		}
		if n != told {
			told = n
			fmt.Printf("Waiting for %d running builds to finish. New ones wait too. Press Ctrl+C to update later.\n", n)
		}
		select {
		case <-stop:
			resume()
			return nil, fmt.Errorf("not updated; the queue carries on as before")
		case <-time.After(time.Second):
		}
	}
	if err := c.Call("POST", "/api/shutdown?force=1&keep=1", nil, nil); err != nil {
		resume()
		return nil, err
	}
	time.Sleep(2 * time.Second)
	return resume, nil
}

func addToPath(dir string) error {
	if runtime.GOOS != "windows" {
		return fmt.Errorf("add %s to PATH in your shell profile", dir)
	}
	script := `$d=$env:PAPERCRANE_DIR; $p=[Environment]::GetEnvironmentVariable('Path','User'); if (($p -split ';') -notcontains $d) { [Environment]::SetEnvironmentVariable('Path', (@($p.TrimEnd(';'), $d) | Where-Object { $_ }) -join ';', 'User') }`
	cmd := exec.Command("powershell", "-NoProfile", "-Command", script)
	cmd.Env = append(os.Environ(), "PAPERCRANE_DIR="+dir)
	return cmd.Run()
}

func control(name string, args []string) int {
	known := map[string]bool{"start": true, "ui": true, "week": true, "status": true, "budget": true, "mode": true, "pause": true, "resume": true, "enable": true,
		"disable": true, "bump": true, "hold": true, "release": true, "cancel": true, "log": true}
	if !known[name] {
		return fail(fmt.Errorf("unknown command %q; see: papercrane help", name))
	}
	c, err := client.Connect(true)
	if err != nil {
		return fail(err)
	}
	set := func(v map[string]any) error { return c.Call("POST", "/api/settings", v, nil) }
	switch name {
	case "start":
		fmt.Println("The service is running.")
	case "ui":
		var a struct {
			Code string `json:"code"`
		}
		if err := c.Call("POST", "/api/login-code", nil, &a); err != nil {
			return fail(err)
		}
		cfg, _ := config.Load(config.Default(16))
		url := fmt.Sprintf("http://127.0.0.1:%d/login?code=%s", cfg.Port, a.Code)
		fmt.Println("Opening the status page. If nothing happens, open this within a minute:\n " + url)
		if runtime.GOOS == "windows" {
			exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
		} else {
			exec.Command("xdg-open", url).Start()
		}
	case "status":
		var s server.State
		if err := c.Call("GET", "/api/state", nil, &s); err != nil {
			return fail(err)
		}
		status(s, len(args) > 0 && args[0] == "--full")
	case "budget":
		f := flag.NewFlagSet("budget", flag.ExitOnError)
		vals := map[string]*float64{"cpu": f.Float64("cpu", -1, "CPU cores"), "ram_gb": f.Float64("ram", -1, "RAM in GB"),
			"min_free_ram_gb": f.Float64("free", -1, "RAM to leave free, in GB")}
		f.Parse(args)
		v := map[string]any{}
		for k, p := range vals {
			if *p >= 0 {
				v[k] = *p
			}
		}
		if len(v) > 0 {
			if err := set(v); err != nil {
				return fail(err)
			}
		}
		var s server.State
		if err := c.Call("GET", "/api/state", nil, &s); err != nil {
			return fail(err)
		}
		fmt.Printf("All builds together may use %g of %d CPU cores and %g of %.0f GB RAM.\nNew builds wait if less than %g GB RAM would stay free.\n",
			s.Budget.CPU, s.Cores, s.Budget.RAMGB, s.TotalGB, s.Budget.MinFreeRAMGB)
		fmt.Println(describe(s))
	case "mode":
		if len(args) > 0 {
			if err := set(map[string]any{"mode": strings.Join(args, " ")}); err != nil {
				return fail(err)
			}
		}
		var s server.State
		if err := c.Call("GET", "/api/state", nil, &s); err != nil {
			return fail(err)
		}
		fmt.Println(describe(s))
		g := s.Config
		fmt.Printf("  auto    %g cores and %g GB while you use the PC\n", g.CPU, g.RAMGB)
		if g.DetectDemanding {
			fmt.Printf("          %g cores and %g GB while a demanding app runs\n", g.Demanding.CPU, g.Demanding.RAMGB)
		}
		if g.AwayMinutes > 0 {
			fmt.Printf("          %g cores and %g GB when it is locked or unused for %d minutes\n", g.Away.CPU, g.Away.RAMGB, g.AwayMinutes)
		}
		fmt.Printf("  manual  %g cores and %g GB, always\n", g.Manual.CPU, g.Manual.RAMGB)
	case "week":
		var w server.Week
		if err := c.Call("GET", "/api/week", nil, &w); err != nil {
			return fail(err)
		}
		week(w)
	case "pause", "resume":
		drain := slices.Contains(args, "--drain")
		if drain && name == "resume" {
			return fail(errors.New("resume has no --drain"))
		}
		args = slices.DeleteFunc(args, func(a string) bool { return a == "--drain" })
		if len(args) > 0 && args[0] == "--project" {
			dir, err := filepath.Abs(strings.Join(args[1:], " "))
			if err != nil {
				return fail(err)
			}
			if st, err := os.Stat(dir); name == "pause" && (err != nil || !st.IsDir()) {
				return fail(fmt.Errorf("there is no folder %s", dir))
			}
			p := config.FindProject(dir)
			if err := set(map[string]any{name + "_project": p.Main, "freeze": name == "pause" && !drain}); err != nil {
				return fail(err)
			}
			if name == "resume" {
				fmt.Println("Resumed", p.Name+".")
			} else {
				fmt.Printf("Paused %s. Its running builds %s, and new ones wait.\n", p.Name, carry(!drain))
			}
			return 0
		}
		if slices.Contains(args, "--project") {
			return fail(fmt.Errorf("a pause of one project has no time limit; put --project first: papercrane %s --project [folder]", name))
		}
		v := map[string]any{"paused": name == "pause", "freeze": name == "pause" && !drain}
		if name == "pause" && len(args) > 0 {
			d, err := pauseTime(args[0])
			if err != nil {
				return fail(err)
			}
			v["pause_minutes"] = d
		}
		var cfg config.Config
		if err := c.Call("POST", "/api/settings", v, &cfg); err != nil {
			return fail(err)
		}
		if name == "resume" {
			fmt.Println("Resumed.")
		} else {
			fmt.Printf("Paused%s. Running builds %s, and new ones wait.\n", until(cfg), carry(!drain))
		}
	case "enable", "disable":
		if len(args) > 0 && args[0] == "--all" {
			if err := set(map[string]any{"all_projects": name == "enable"}); err != nil {
				return fail(err)
			}
			fmt.Printf("All projects: %sd\n", name)
			return 0
		}
		dir := "."
		if len(args) > 0 {
			dir = args[0]
		}
		dir, err := filepath.Abs(dir)
		if err != nil {
			return fail(err)
		}
		if st, err := os.Stat(dir); name == "enable" && (err != nil || !st.IsDir()) {
			return fail(fmt.Errorf("there is no folder %s", dir))
		}
		p := config.FindProject(dir)
		if err := set(map[string]any{name: p.Main}); err != nil {
			return fail(err)
		}
		fmt.Printf("%sd %s\n", strings.ToUpper(name[:1])+name[1:], p.Main)
	default:
		if len(args) == 0 {
			return fail(fmt.Errorf("which job? For example: papercrane %s 12", name))
		}
		id, err := strconv.Atoi(args[0])
		if err != nil {
			return fail(fmt.Errorf("%q isn't a job number", args[0]))
		}
		if name == "log" {
			if err := server.CopyLog(os.Stdout, id, true); err != nil {
				return fail(fmt.Errorf("job %d has no log", id))
			}
			return 0
		}
		if err := c.Call("POST", fmt.Sprintf("/api/jobs/%d/%s", id, name), nil, nil); err != nil {
			return fail(err)
		}
		fmt.Println("Done.")
	}
	return 0
}

// carry says what a pause does with running builds.
func carry(freeze bool) string {
	if freeze {
		return "stop where they are"
	}
	return "finish first"
}

// pauseTime reads how many minutes to pause: 45, 45m or 1h30m.
func pauseTime(s string) (int, error) {
	if n, err := strconv.Atoi(s); err == nil {
		s = fmt.Sprintf("%dm", n)
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < time.Minute || d > 24*time.Hour {
		return 0, fmt.Errorf("%q isn't a time from 1 minute to 24 hours; for example: papercrane pause 1h", s)
	}
	return int(d.Minutes()), nil
}

func status(s server.State, full bool) {
	fmt.Printf("Budget: %g of %d cores, %g of %.0f GB RAM. %.1f GB free now.", s.Budget.CPU, s.Cores, s.Budget.RAMGB, s.TotalGB, s.FreeGB)
	if s.Config.Paused {
		fmt.Print(" PAUSED" + until(s.Config) + ".")
	}
	fmt.Println()
	fmt.Println(describe(s))
	if s.Error != "" {
		fmt.Println("Problem:", s.Error)
	}
	for _, p := range s.Config.PausedProjects {
		fmt.Printf("Paused project: %s. To go on, run: papercrane resume --project \"%s\"\n", filepath.Base(p), p)
	}
	defer func() {
		if len(s.Flaky) > 0 {
			fmt.Println("Flaky checks, which failed and then passed on the same code:")
		}
		for _, f := range s.Flaky {
			fmt.Printf("  %s, %s: %s (job %d failed, job %d passed, %s)\n", f.Project, f.Check, server.Names(f.Tests, 5, "no test named"), f.Failed, f.Passed, f.At.Format("2 Jan 15:04"))
		}
	}()
	running := 0
	for _, j := range s.Active {
		if j.State == server.Running {
			running++
		}
	}
	fmt.Printf("%d running, %d waiting.\n", running, len(s.Active)-running)
	// What runs, then the queue in order, then what is on hold.
	rank := func(j server.Job) int {
		switch {
		case j.State == server.Running:
			return 0
		case j.Place == 0:
			return math.MaxInt
		}
		return j.Place
	}
	slices.SortStableFunc(s.Active, func(a, b server.Job) int { return cmp.Compare(rank(a), rank(b)) })
	for _, j := range s.Active {
		name := j.Name()
		if r := []rune(name); len(r) > 80 {
			name = string(r[:77]) + "..."
		}
		if j.State == server.Running {
			state := "running"
			if j.Frozen {
				state = "paused "
			}
			fmt.Printf("%5d  %s %-7s %-18s %.1f cores %.1f GB  %s\n", j.ID, state, j.Worked().Round(time.Second), j.Project, j.NowCPU, j.NowRAMGB, name)
			for _, s := range []string{j.Why, j.Hint} {
				if s != "" {
					fmt.Println("         " + s)
				}
			}
		} else {
			fmt.Printf("%5d  waiting %-7s %-18s %s\n         %s\n", j.ID, time.Since(j.Queued).Round(time.Second), j.Project, name, waiting(j))
		}
		if full {
			fmt.Println("         " + strings.ReplaceAll(strings.TrimSpace(j.Command), "\n", "\n         "))
		}
	}
}

// waiting says where a job is in the queue, when it may start and why it waits.
func waiting(j server.Job) string {
	if j.Place == 0 {
		return j.Why
	}
	s := fmt.Sprintf("number %d", j.Place)
	if j.StartsIn > 0 {
		s += fmt.Sprintf(", starts in about %d min", max(1, (j.StartsIn+30)/60))
	}
	if j.Why != "" {
		s += ": " + j.Why
	}
	return s
}

func describe(s server.State) string {
	switch b := s.Budget; b.Kind {
	case "demanding":
		return "Builds are stepping aside for " + b.Name + "."
	case "away":
		return "Mode: auto. You are away, so builds may use more until you are back."
	case "manual":
		return "Mode: manual. `papercrane mode auto` goes back."
	}
	return "Mode: auto. You are using the PC, so the normal budget applies."
}
