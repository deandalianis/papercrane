package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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
	"github.com/deandalianis/papercrane/internal/server"
)

// fakeClaude stands in for the Claude Code CLI. It makes a file, waits for one
// named "go" and runs the test command the way the real one does: as the hook says.
func fakeClaude() int {
	b, _ := io.ReadAll(os.Stdin)
	brief := string(b)
	arg := func(name string) string { return os.Args[slices.Index(os.Args, name)+1] }
	say := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	type m = map[string]any
	say(m{"type": "assistant", "message": m{"content": []m{{"type": "text", "text": "Hello from " + os.Getenv("ANTHROPIC_MODEL")}}}})
	os.WriteFile("made.txt", []byte("x"), 0o600)
	for strings.Contains(brief, "WAIT") {
		if _, err := os.Stat("go"); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	var set struct {
		Hooks struct {
			PreToolUse []struct {
				Hooks []struct {
					Command string
					Args    []string
				}
			}
		}
	}
	json.Unmarshal([]byte(arg("--settings")), &set)
	h := set.Hooks.PreToolUse[0].Hooks[0]
	cwd, _ := os.Getwd()
	event, _ := json.Marshal(m{"tool_name": "Bash", "tool_input": m{"command": "bash run_tests.sh"}, "cwd": cwd})
	c := exec.Command(h.Command, h.Args...)
	c.Stdin = strings.NewReader(string(event))
	out, _ := c.Output()
	ticket := regexp.MustCompile(`run --ticket (\w+)`).FindStringSubmatch(string(out))
	if ticket == nil || !strings.Contains(string(out), `"permissionDecision":"allow"`) {
		say(m{"type": "result", "is_error": true, "result": "the hook said " + string(out)})
		return 1
	}
	c = exec.Command(h.Command, "run", "--ticket", ticket[1])
	out, err := c.CombinedOutput()
	say(m{"type": "result", "is_error": err != nil, "result": strings.TrimSpace(string(out)), "num_turns": 2})
	return 0
}

type agents struct {
	*shell
	brief string
}

func newAgents(t *testing.T, test string) agents {
	s := newShell(t)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"data":[{"id":"small-model"}]}`) }))
	t.Cleanup(model.Close)
	bin := t.TempDir()
	name := "claude"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	b, err := os.ReadFile(os.Args[0])
	if err == nil {
		err = os.WriteFile(filepath.Join(bin, name), b, 0o755)
	}
	if err != nil {
		t.Fatal(err)
	}
	s.vars = append(slices.Clone(s.vars), "STRATA_BASE_URL="+model.URL, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	s.write("AGENTS.md", "- Plane project: SHOP\n- Test command: `bash run_tests.sh`\n")
	s.write("run_tests.sh", test)
	return agents{s, filepath.Join(t.TempDir(), "brief.md")}
}

// start hands out work and returns what waits for its result.
func (a agents) start(brief string) func() (agent.Result, int) {
	a.t.Helper()
	if err := os.WriteFile(a.brief, []byte(brief), 0o600); err != nil {
		a.t.Fatal(err)
	}
	n := len(a.state().Active)
	c := a.cmd("", "agent", "run", "--brief", a.brief, "--test", "bash run_tests.sh")
	var out strings.Builder
	c.Stdout = &out
	if err := c.Start(); err != nil {
		a.t.Fatal(err)
	}
	a.until("the agent is in the queue", func(s server.State) bool { return len(s.Active) > n })
	return func() (r agent.Result, code int) {
		c.Wait()
		if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &r); err != nil {
			a.t.Errorf("printed %q", out.String())
		}
		return r, c.ProcessState.ExitCode()
	}
}

func TestAgentTestsRunWhileTheQueueIsPaused(t *testing.T) {
	a := newAgents(t, "echo all good\n")
	if out := a.must("agent", "check"); !strings.Contains(out, `"model":"small-model"`) {
		t.Fatal(out)
	}
	wait := a.start("# Add a cart\nWAIT")
	a.until("it runs", func(s server.State) bool { return count(s, server.Running) == 1 })
	a.must("pause")
	a.must("pause", "--project")
	plain := a.build("", "1", "1", "0", "1", "0")
	plain.Start()
	a.until("a build waits", func(s server.State) bool { return count(s, server.Queued) == 1 })
	a.write("go", "")
	r, code := wait()
	if code != 0 || r.Status != "done" || !strings.Contains(r.Summary, "all good") || r.Turns != 2 || !slices.Contains(r.Changed, "made.txt") {
		t.Fatalf("exit %d, %+v", code, r)
	}
	s := a.state()
	if count(s, server.Queued) != 1 {
		t.Error("the other build didn't wait")
	}
	if len(s.History) != 2 || !s.History[0].Strata || s.History[0].Title != "Agent: Add a cart" || s.History[1].Parent != s.History[0].ID {
		t.Errorf("history %+v", s.History)
	}
	if log := a.must("log", fmt.Sprint(s.History[0].ID)); !strings.Contains(log, "Hello from small-model") {
		t.Errorf("log %s", log)
	}
	a.must("resume", "--project")
	a.must("resume")
	if plain.Wait() != nil {
		t.Error("the build failed")
	}
	if w := a.must("week"); !strings.Contains(w, "2 jobs") { // without the agent itself
		t.Error(w)
	}
}

func TestAgentsTakeTurnsAndStop(t *testing.T) {
	a := newAgents(t, "sleep 60\n")
	one := a.start("WAIT one")
	a.until("it runs", func(s server.State) bool { return count(s, server.Running) == 1 })
	two := a.start("WAIT two")
	s := a.until("the second one waits", func(s server.State) bool { return len(s.Active) == 2 && s.Active[1].Why != "" })
	if w := s.Active[1].Why; w != "another agent is running" && !strings.Contains(w, "same folder") {
		t.Errorf("it waits because %q", w)
	}
	a.must("cancel", fmt.Sprint(s.Active[1].ID))
	if r, code := two(); code != 1 || r.Status != "stopped" {
		t.Errorf("exit %d, %+v", code, r)
	}
	a.write("go", "")
	a.until("its tests run", func(s server.State) bool { return count(s, server.Running) == 2 })
	a.must("cancel", fmt.Sprint(s.Active[0].ID))
	if r, code := one(); code != 1 || r.Status != "stopped" || !strings.Contains(r.Summary, "cancelled by the user") {
		t.Errorf("exit %d, %+v", code, r)
	}
	a.until("its tests end too", func(s server.State) bool { return len(s.Active) == 0 })
}

func TestNoAgentWithoutStrata(t *testing.T) {
	a := newAgents(t, "true\n")
	os.WriteFile(a.brief, []byte("x"), 0o600)
	a.vars = append(a.vars, "STRATA_BASE_URL=http://127.0.0.1:1")
	for _, args := range [][]string{{"check"}, {"run", "--brief", a.brief, "--test", "bash run_tests.sh"}} {
		c := a.cmd("", append([]string{"agent"}, args...)...)
		out, _ := c.Output()
		if c.ProcessState.ExitCode() != 3 || !strings.Contains(string(out), "isn't answering") {
			t.Errorf("%v: %v, %s", args, c.ProcessState, out)
		}
	}
	if n := len(a.state().Active); n != 0 {
		t.Errorf("%d jobs", n)
	}
}

func TestAgentsRunOnlyWhatTheyMay(t *testing.T) {
	a := newAgents(t, "true\n")
	a.vars = append(a.vars, agent.JobVar+"=5", agent.AllowVar+`=["bash run_tests.sh","npm test:*"]`)
	for cmd, want := range map[string]string{
		"bash run_tests.sh": "allow", "npm test -- cart": "allow",
		"bash run_tests.sh | tail -5": "deny", "cd web && npm test": "deny", "npm test; npm run build": "deny",
		"npm run build": "deny", "PAPERCRANE_FIRST=1 npm test && npm run build": "deny",
		"git status": "", "echo hello": "", // left to the CLI
	} {
		h := hook1(t, a.env, map[string]any{"tool_name": "Bash", "cwd": a.dir, "tool_input": map[string]any{"command": cmd}})
		if got, _ := h["permissionDecision"].(string); got != want {
			t.Errorf("%q: got %q, want %q", cmd, got, want)
		}
	}
	h := hook1(t, a.env, map[string]any{"tool_name": "PowerShell", "cwd": a.dir, "tool_input": map[string]any{"command": "npm test $(npm run build)"}})
	if h["permissionDecision"] != "deny" {
		t.Errorf("PowerShell: got %v", h)
	}
}
