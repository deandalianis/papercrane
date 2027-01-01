// Package hook connects Claude Code to the queue.
package hook

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/deandalianis/papercrane/internal/agent"
	"github.com/deandalianis/papercrane/internal/client"
	"github.com/deandalianis/papercrane/internal/config"
)

const (
	maxTimeoutMS = 600_000 // the longest Claude Code lets a command run
	holdSeconds  = 570     // hand back a job number before that
)

type input struct {
	Tool    string         `json:"tool_name"`
	Input   map[string]any `json:"tool_input"`
	Cwd     string         `json:"cwd"`
	Session string         `json:"session_id"`
	Agent   string         `json:"agent_type"`
	Chat    string         `json:"transcript_path"`
}

type output struct {
	Hook    *decision `json:"hookSpecificOutput,omitempty"`
	Message string    `json:"systemMessage,omitempty"`
}

type decision struct {
	Event    string         `json:"hookEventName"`
	Decision string         `json:"permissionDecision,omitempty"`
	Reason   string         `json:"permissionDecisionReason,omitempty"`
	Updated  map[string]any `json:"updatedInput,omitempty"`
}

// Words an agent can put in front of a command: PAPERCRANE_FRESH=1 runs a check
// even if nothing has changed, PAPERCRANE_FIRST=1 goes ahead of other jobs, and
// PAPERCRANE_QUIET=1 runs alone because it measures performance.
var options = regexp.MustCompile(`(?i)(?:\$env:|\bexport\s+)?PAPERCRANE_(FRESH|FIRST|QUIET)\s*=\s*["']?1["']?(?:\s*(?:;|&&)\s*|\s+)`)

var lookCmd = regexp.MustCompile(`^(?:&\s*)?"([^"]+)"\s+(?:status|log\s+\d+)$`)
var waitCmd = regexp.MustCompile(`^(?:&\s*)?"([^"]+)"\s+wait\s+(\d+)$`)

// Handle answers one PreToolUse event. When anything goes wrong it answers
// nothing, so Claude Code carries on as if papercrane weren't there.
func Handle(in io.Reader, out io.Writer, connect func() error) {
	var ev input
	if json.NewDecoder(in).Decode(&ev) != nil {
		return
	}
	shell := map[string]string{"Bash": "bash", "PowerShell": "powershell"}[ev.Tool]
	cmd, _ := ev.Input["command"].(string)
	if shell == "" || cmd == "" || ev.Cwd == "" {
		return
	}
	send := func(o output) { json.NewEncoder(out).Encode(o) }
	exe := filepath.ToSlash(client.Exe())

	if m := waitCmd.FindStringSubmatch(strings.TrimSpace(cmd)); m != nil && config.Same(m[1], exe) {
		// Waiting for a result is harmless, and may use the full time limit.
		if bg, _ := ev.Input["run_in_background"].(bool); bg {
			ev.Input["command"] = strings.TrimSpace(cmd) + " --hold 0"
		} else {
			ev.Input["command"] = fmt.Sprintf("%s --hold %d", strings.TrimSpace(cmd), holdSeconds)
			ev.Input["timeout"] = maxTimeoutMS
		}
		send(output{Hook: &decision{Event: "PreToolUse", Decision: "allow", Reason: "waiting for a papercrane job", Updated: ev.Input}})
		return
	}
	if m := lookCmd.FindStringSubmatch(strings.TrimSpace(cmd)); m != nil && config.Same(m[1], exe) {
		send(output{Hook: &decision{Event: "PreToolUse", Decision: "allow", Reason: "only looks at the papercrane queue"}})
		return
	}
	if strings.Contains(cmd, exe) {
		return
	}

	cfg, err := config.Load(config.Default(16))
	if err != nil {
		send(output{Message: "papercrane is off until this is fixed: " + err.Error()})
		return
	}
	if !cfg.AllProjects && len(cfg.Projects) == 0 {
		return
	}
	first, fresh, quiet := false, false, false
	for _, m := range options.FindAllStringSubmatch(cmd, -1) {
		first = first || strings.EqualFold(m[1], "FIRST")
		fresh = fresh || strings.EqualFold(m[1], "FRESH")
		quiet = quiet || strings.EqualFold(m[1], "QUIET")
	}
	cmd = options.ReplaceAllString(cmd, "")
	r, project, err := client.Classify(cfg, ev.Cwd, cmd, shell, quiet)
	if !cfg.Enabled(project) {
		return
	}
	if err != nil {
		send(output{Message: "papercrane skipped this project: " + err.Error()})
		return
	}
	if !r.Heavy {
		return
	}
	rulesFrom := []string{os.Getenv("CLAUDE_PROJECT_DIR"), ev.Cwd, project.Worktree, project.Main}
	v := judge(gather(rulesFrom, cfg.ExtraSettings), ev.Tool, cmd, shell)
	hold, timeout := holdSeconds, maxTimeoutMS
	if agent.Inside() != 0 {
		// An agent on Strata has its own short list of commands, and time to wait.
		if v = allow; !agent.Allowed(cmd) {
			// The CLI itself would let pipes and cd through, and the build would run
			// inside the agent's job, where nobody counts its cores and RAM.
			send(output{Hook: &decision{Event: "PreToolUse", Decision: "deny", Reason: "Run only one of these, exactly as written, from the worktree folder and without cd, pipes or redirects: " + os.Getenv(agent.AllowVar)}})
			return
		}
		hold, timeout = 24*60*60, 24*60*60*1000
	}
	if v == deny {
		return // Claude Code blocks the original itself
	}
	if err := connect(); err != nil {
		send(output{Message: "papercrane isn't available, so this build runs without the queue: " + err.Error()})
		return
	}
	b := make([]byte, 6)
	rand.Read(b)
	id := hex.EncodeToString(b)
	t := client.Ticket{Command: r.Rest, Shell: shell, Rule: r.Rule, CPU: r.CPU, RAMGB: r.RAMGB, Env: r.Env, Share: r.Share,
		Limit: r.Limit, First: first, Quiet: r.Quiet,
		Reuse:      r.Reuse && !fresh && cfg.ReuseMinutes > 0,
		HoldSecond: hold, Session: ev.Session, Agent: ev.Agent, Chat: ev.Chat, Title: r.Title, Check: r.Check, Taps: r.Taps, Piped: r.Piped, Early: r.Early}
	if bg, _ := ev.Input["run_in_background"].(bool); bg {
		t.HoldSecond = 0
	} else {
		ev.Input["timeout"] = timeout
	}
	if client.SaveTicket(id, t) != nil {
		return
	}
	call := fmt.Sprintf(`"%s" run --ticket %s # %s`, exe, id, label(r.Rest))
	if shell == "powershell" {
		call = "& " + call
	}
	prefix := r.Prefix
	if prefix != "" && !strings.HasSuffix(prefix, "\n") {
		prefix += " "
	}
	ev.Input["command"] = prefix + call
	d := &decision{Event: "PreToolUse", Updated: ev.Input}
	switch v {
	case allow:
		d.Decision, d.Reason = "allow", "your rules allow: "+cmd
	case ask:
		d.Decision, d.Reason = "ask", "Runs through papercrane: "+cmd
	}
	send(output{Hook: d})
}

var unsafe = regexp.MustCompile(`[^\w ./:=@,+-]+`)

// label is a readable, inert version of the command for the comment.
func label(s string) string {
	s = strings.Join(strings.Fields(unsafe.ReplaceAllString(s, " ")), " ")
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}
