package client

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/deandalianis/papercrane/internal/agent"
	"github.com/deandalianis/papercrane/internal/config"
	"github.com/deandalianis/papercrane/internal/server"
)

// RunAgent queues a piece of work for an agent on Strata and waits for it.
func RunAgent(s agent.Spec, session, chat string) agent.Result {
	no := func(err error) agent.Result { return agent.Result{Status: "unavailable", Summary: err.Error()} }
	if agent.Inside() != 0 || os.Getenv("PAPERCRANE_JOB") != "" {
		return no(errors.New("a job can't start an agent"))
	}
	if err := s.Check(); err != nil {
		return agent.Result{Status: "failed", Summary: err.Error()}
	}
	if cfg, err := config.Load(config.Default(16)); err == nil && cfg.Agents == 0 {
		return no(errors.New("agents are turned off in the settings of papercrane"))
	}
	if _, err := agent.Look(s.URL); err != nil {
		return no(err)
	}
	c, err := Connect(true)
	if err != nil {
		return no(err)
	}
	b := make([]byte, 6)
	rand.Read(b)
	file := config.Path("agents", hex.EncodeToString(b)+".json")
	sweep()
	if err := config.WriteJSON(file, s); err != nil {
		return no(err)
	}
	defer os.Remove(file)
	work := server.Submit{Command: "Agent: " + s.Title(), Title: "Agent: " + s.Title(), Shell: "argv",
		Argv: []string{Exe(), "_agent", file}, Cwd: s.Worktree, Env: os.Environ(), Rule: "agent", CPU: 0.5, RAMGB: 1,
		Session: session, Chat: chat, Strata: true}
	for tries := 3; ; tries-- {
		var a struct{ ID int }
		if err := c.Call("POST", "/api/submit", work, &a); err != nil {
			return no(err)
		}
		say("the agent is job %d. Its log: papercrane log %d", a.ID, a.ID)
		_, j := c.follow(a.ID, 0, false)
		if j == nil {
			return agent.Result{Status: "stopped", Summary: "Lost contact with the queue. Look at what the agent changed with git diff."}
		}
		if j.State != server.Lost || !j.Started.IsZero() {
			return AgentResult(j)
		}
		// The service restarted before the agent began, so it has done nothing yet.
		time.Sleep(3 * time.Second)
		if c, err = Connect(true); err != nil || tries == 0 {
			return no(errors.New("the queue stopped before the agent could start"))
		}
	}
}

// sweep drops work that never ran.
func sweep() {
	list, _ := os.ReadDir(config.Path("agents"))
	for _, e := range list {
		if i, err := e.Info(); err == nil && time.Since(i.ModTime()) > 7*24*time.Hour {
			os.Remove(config.Path("agents", e.Name()))
		}
	}
}

// AgentResult is how an agent's job ended: the last line of its log, unless it
// was stopped before it could write one.
func AgentResult(j *server.Job) (r agent.Result) {
	b, _ := server.Tail(j.ID, 1<<20)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if json.Unmarshal([]byte(lines[len(lines)-1]), &r) == nil && r.Status != "" {
		return r
	}
	return agent.Result{Status: "stopped", Summary: strings.TrimSpace("The agent was stopped. " + j.Note)}
}
