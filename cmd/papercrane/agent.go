package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/deandalianis/papercrane/internal/agent"
	"github.com/deandalianis/papercrane/internal/client"
	"github.com/deandalianis/papercrane/internal/config"
	"github.com/deandalianis/papercrane/internal/hook"
)

// many is a flag that can be given more than once.
type many []string

func (m *many) String() string     { return strings.Join(*m, ", ") }
func (m *many) Set(v string) error { *m = append(*m, v); return nil }

// agentCommand is `papercrane agent`. Both forms print one line of JSON.
func agentCommand(args []string) int {
	if len(args) == 1 && args[0] == "check" {
		m, err := agent.Look(agent.URL())
		if err == nil {
			_, err = agent.CLI()
		}
		if err != nil {
			b, _ := json.Marshal(map[string]any{"ok": false, "reason": err.Error()})
			fmt.Println(string(b))
			return agent.Unavailable
		}
		b, _ := json.Marshal(map[string]any{"ok": true, "model": m.Name, "context": m.Context})
		fmt.Println(string(b))
		return 0
	}
	if len(args) == 0 || args[0] != "run" {
		return fail(errors.New("use: papercrane agent check, or: papercrane agent run --brief FILE --test \"command\""))
	}
	f := flag.NewFlagSet("agent run", flag.ExitOnError)
	dir := f.String("worktree", ".", "the folder it works in")
	brief := f.String("brief", "", "a file that says what to do")
	test := f.String("test", "", "the command that runs the tests")
	effort := f.String("effort", "medium", "how much it thinks: low, medium, high or max")
	minutes := f.Float64("minutes", 0, "stop it after this long, including the time its tests wait; 0 has no limit")
	var allow, fetch many
	f.Var(&allow, "allow", "another command it may run; one that ends in :* takes any arguments")
	f.Var(&fetch, "fetch", "a domain it may fetch pages from")
	f.Parse(args[1:])
	if f.NArg() > 0 {
		return fail(fmt.Errorf("unexpected %q", f.Arg(0)))
	}
	text, err := os.ReadFile(*brief)
	if err != nil {
		return fail(fmt.Errorf("the brief can't be read: %w", err))
	}
	full, err := filepath.Abs(*dir)
	if err != nil {
		return fail(err)
	}
	cli, err := agent.CLI()
	r := agent.Result{Status: "unavailable"}
	if err != nil {
		r.Summary = err.Error()
	} else {
		session, chat := hook.Chat()
		r = client.RunAgent(agent.Spec{Worktree: full, Brief: strings.TrimPrefix(string(text), "\ufeff"), Test: *test, Allow: allow,
			Domains: fetch, Effort: *effort, Minutes: *minutes, URL: agent.URL(), CLI: cli, Config: config.Path("agent-config")}, session, chat)
	}
	fmt.Println(r.Line())
	return r.Code()
}

// agentJob is the job itself. Its output is the log, and its last line the result.
func agentJob(args []string) int {
	var s agent.Spec
	r := agent.Result{Status: "failed", Summary: "this agent's work has expired; start it again"}
	if len(args) == 1 {
		if b, err := os.ReadFile(args[0]); err == nil && json.Unmarshal(b, &s) == nil {
			r = agent.Run(s, client.Exe(), os.Getenv("PAPERCRANE_JOB"), os.Stdout)
		}
	}
	fmt.Println("\n" + r.Line())
	return r.Code()
}
