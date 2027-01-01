package main

import (
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/deandalianis/papercrane/internal/client"
	"github.com/deandalianis/papercrane/internal/config"
	"github.com/deandalianis/papercrane/internal/hook"
	"github.com/deandalianis/papercrane/internal/server"
	"github.com/deandalianis/papercrane/internal/startup"
)

// doctor checks the setup and says how to put right what is wrong. It changes
// nothing, and returns 1 if something needs fixing.
func doctor() int {
	bad := 0
	ok := func(text string, a ...any) { fmt.Printf("  ok    "+text+"\n", a...) }
	note := func(text string, a ...any) { fmt.Printf("  note  "+text+"\n", a...) }
	fix := func(how, text string, a ...any) {
		bad++
		fmt.Printf("  FIX   "+text+"\n        "+how+"\n", a...)
	}
	fmt.Printf("papercrane %s on %s/%s\n", server.Version, runtime.GOOS, runtime.GOARCH)

	exe := config.Program()
	if out, err := exec.Command(exe, "version").Output(); err != nil {
		fix("Run: papercrane setup", "papercrane isn't installed in its own folder")
	} else if v := strings.TrimPrefix(strings.TrimSpace(string(out)), "papercrane "); v != server.Version {
		note("Installed is version %s, and this is %s. To install this one, run: papercrane setup", v, server.Version)
	} else {
		ok("Installed")
	}

	switch at, off, err := hook.Installed(hook.UserSettings()); {
	case err != nil:
		fix("Put the file right, then run: papercrane setup", "Claude Code's settings can't be read: %v", err)
	case at == "":
		fix("Run: papercrane setup", "Claude Code doesn't send its builds to the queue, because the hook is missing")
	case off:
		fix(`Remove "disableAllHooks" from its settings`, "Claude Code has all hooks turned off, so builds skip the queue")
	case !config.Same(at, exe):
		fix("Run: papercrane setup", "Claude Code's hook starts another copy of papercrane: %s", at)
	default:
		ok("Claude Code sends its builds here")
	}

	cfg, err := config.Load(config.Default(16))
	switch {
	case err != nil:
		fix("Put the file right", "The settings can't be read: %v", err)
	case cfg.AllProjects:
		ok("All projects are managed")
	case len(cfg.Projects) == 0:
		fix("Run: papercrane enable --all, or in a project: papercrane enable", "No project is managed, so nothing is queued")
	default:
		ok("%d projects are managed", len(cfg.Projects))
	}

	var s server.State
	if _, err := server.Token(); err != nil {
		fix("Make that file readable, or delete it", "The secret of the service can't be read: %v", err)
	} else if c, err := client.Connect(false); err != nil && answers(cfg.Port) {
		fix("If papercrane itself hangs, run: papercrane stop --force", "The service can't be reached: %v", err)
	} else if err != nil {
		note("The service isn't running. It starts with the next build, or with: papercrane start")
	} else if err := c.Call("GET", "/api/state", nil, &s); err != nil {
		fix("Run: papercrane stop, then: papercrane start", "The service doesn't answer properly: %v", err)
	} else {
		if s.Version != server.Version {
			note("The running service is version %s", s.Version)
		} else {
			ok("The service is running")
		}
		if s.Error != "" {
			fix("See the message", "The service reports a problem: %s", s.Error)
		}
		if s.Config.Paused {
			note("The queue is paused%s, and running builds "+carry(s.Config.Frozen)+". To go on, run: papercrane resume", until(s.Config))
		}
		for _, j := range s.Active {
			if j.Hint != "" {
				note("Job %d: %s", j.ID, j.Hint)
			}
		}
	}

	if _, err := exec.LookPath("git"); err != nil {
		note("Git isn't on PATH, so checks that already passed can't be skipped")
	}
	switch startup.State() {
	case "on":
		ok("It starts when you sign in to Windows")
	case "off":
		note("It doesn't start when you sign in to Windows. To change that, run: papercrane startup on")
	}
	if bad > 0 {
		fmt.Printf("\n%d to fix.\n", bad)
		return 1
	}
	fmt.Println("\nEverything works. To also test limits and measuring, run: papercrane selftest")
	return 0
}

// answers reports whether any program listens on a port of this PC.
func answers(port int) bool {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
	if err == nil {
		c.Close()
	}
	return err == nil
}

// until says when a pause ends by itself, if it does.
func until(c config.Config) string {
	if c.PausedUntil.IsZero() {
		return ""
	}
	return " until " + c.PausedUntil.Local().Format("15:04")
}
