// Package agent runs a coding agent on Strata, a local model server. It starts the
// Claude Code CLI against Strata in one worktree, with a brief and few tools.
//
// This is not a sandbox: the test command and the allowed commands run code that
// the model wrote, with the rights of the user.
package agent

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Exit codes of a run.
const (
	Done        = 0
	Failed      = 1
	Unavailable = 3
)

const (
	defaultURL     = "http://127.0.0.1:47831"
	defaultContext = 32768
	day            = 24 * time.Hour
)

// Efforts are how much the model may think.
var Efforts = []string{"low", "medium", "high", "max"}

// Spec is one piece of work for an agent.
type Spec struct {
	Worktree string   `json:"worktree"`
	Brief    string   `json:"brief"`
	Test     string   `json:"test"`
	Allow    []string `json:"allow,omitempty"`   // more commands; one that ends in ":*" takes any arguments
	Domains  []string `json:"domains,omitempty"` // it may fetch pages from
	Effort   string   `json:"effort"`
	Minutes  float64  `json:"minutes,omitempty"` // 0 has no limit
	URL      string   `json:"url"`
	CLI      string   `json:"cli"`
	Config   string   `json:"config"` // the CLI's own settings and history
}

// Result is what a run reports, as the last line of its log.
type Result struct {
	Status  string   `json:"status"` // done, failed, timeout, unavailable or stopped
	Summary string   `json:"summary"`
	Changed []string `json:"changed_files"`
	Seconds int      `json:"seconds"`
	Turns   int      `json:"turns"`
	Denied  []string `json:"denied_tools"`
}

// Code is the exit code for a result.
func (r Result) Code() int {
	switch r.Status {
	case "done":
		return Done
	case "unavailable":
		return Unavailable
	}
	return Failed
}

// Line is the result as one line of JSON.
func (r Result) Line() string {
	if r.Changed == nil {
		r.Changed = []string{}
	}
	if r.Denied == nil {
		r.Denied = []string{}
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(r)
	return strings.TrimSpace(b.String())
}

// Model is what Strata has loaded.
type Model struct {
	Name    string `json:"model"`
	Context int    `json:"context"`
}

// URL is Strata's address: STRATA_BASE_URL or the default.
func URL() string {
	u := strings.TrimRight(strings.TrimSpace(cmp.Or(os.Getenv("STRATA_BASE_URL"), defaultURL)), "/")
	if len(u) > 3 && strings.EqualFold(u[len(u)-3:], "/v1") {
		u = u[:len(u)-3]
	}
	return u
}

// Look asks Strata which model is loaded.
func Look(url string) (Model, error) {
	c := http.Client{Timeout: 5 * time.Second}
	r, err := c.Get(url + "/v1/models")
	if err != nil {
		return Model{}, fmt.Errorf("Strata isn't answering at %s", url)
	}
	defer r.Body.Close()
	var body struct {
		Data []struct {
			ID      string          `json:"id"`
			Status  json.RawMessage `json:"status"`
			Context float64         `json:"context_length"`
			Meta    struct {
				Context float64 `json:"n_ctx"`
			} `json:"meta"`
		} `json:"data"`
	}
	if r.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&body) != nil {
		return Model{}, fmt.Errorf("what answers at %s isn't Strata", url)
	}
	for _, m := range body.Data {
		var st struct{ Value string }
		json.Unmarshal(m.Status, &st)
		if m.ID != "" && (st.Value == "" || st.Value == "loaded") {
			return Model{m.ID, int(cmp.Or(m.Context, m.Meta.Context, defaultContext))}, nil
		}
	}
	return Model{}, fmt.Errorf("Strata at %s has no model loaded", url)
}

// CLI finds the Claude Code CLI: the one on the PATH, or else the newest copy
// that the desktop app downloaded.
func CLI() (string, error) {
	if p, err := exec.LookPath("claude"); err == nil {
		return p, nil
	}
	found, _ := filepath.Glob(filepath.Join(os.Getenv("LOCALAPPDATA"), "Claude-Data", "*", "claude-code", "*", "*", "claude.exe"))
	if len(found) == 0 || os.Getenv("LOCALAPPDATA") == "" {
		return "", errors.New("the Claude Code CLI wasn't found")
	}
	return slices.MaxFunc(found, func(a, b string) int { return slices.Compare(version(a), version(b)) }), nil
}

func version(path string) (v []int) {
	for _, p := range strings.Split(filepath.Base(filepath.Dir(filepath.Dir(path))), ".") {
		n, _ := strconv.Atoi(p)
		v = append(v, n)
	}
	return v
}

// Commands lists all that the agent may run, the test command first.
func (s Spec) Commands() (all []string) {
	for _, c := range slices.Concat([]string{s.Test}, s.Allow, []string{"git status", "git diff"}) {
		if c = strings.TrimSpace(c); c != "" && !slices.Contains(all, c) {
			all = append(all, c)
		}
	}
	return all
}

// Check rejects a spec that can't run.
func (s Spec) Check() error {
	switch {
	case strings.TrimSpace(s.Brief) == "":
		return errors.New("the brief is empty")
	case strings.TrimSpace(s.Test) == "":
		return errors.New("an agent needs a test command")
	case !slices.Contains(Efforts, s.Effort):
		return fmt.Errorf("the effort is %s, not %q", strings.Join(Efforts, ", "), s.Effort)
	case !(s.Minutes >= 0):
		return errors.New("the time limit can't be negative")
	}
	for _, c := range s.Commands() {
		// The CLI reads a star as any text, and the hook doesn't.
		if strings.Contains(strings.TrimSuffix(c, ":*"), "*") {
			return fmt.Errorf("a command can't contain a star, except as :* at its end: %s", c)
		}
	}
	if st, err := os.Stat(s.Worktree); err != nil || !st.IsDir() {
		return fmt.Errorf("the worktree %s doesn't exist", s.Worktree)
	}
	// Settings there would widen what the agent may do.
	b, err := os.ReadFile(filepath.Join(s.Config, "settings.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var set map[string]json.RawMessage
	if err != nil || json.Unmarshal(bytes.TrimPrefix(b, []byte("\ufeff")), &set) != nil {
		return fmt.Errorf("%s can't be read", filepath.Join(s.Config, "settings.json"))
	}
	for _, k := range []string{"permissions", "hooks", "enabledPlugins"} {
		if _, ok := set[k]; ok {
			return fmt.Errorf("%s sets %s, which would widen what agents may do", filepath.Join(s.Config, "settings.json"), k)
		}
	}
	return nil
}

// Args are the arguments for the CLI. The brief goes in on its input. hook is
// the program that puts the agent's tests in the queue.
func (s Spec) Args(hook string) []string {
	tools := []string{"Read", "Glob", "Grep", "Edit", "Write", "Bash"}
	allowed := []string{"Read(./**)", "Edit(./**)", "Write(./**)"}
	for _, c := range s.Commands() {
		allowed = append(allowed, "Bash("+c+")")
	}
	for i, d := range s.Domains {
		if i == 0 {
			tools = append(tools, "WebFetch")
		}
		allowed = append(allowed, "WebFetch(domain:"+d+")")
	}
	type object = map[string]any
	settings, _ := json.Marshal(object{"hooks": object{"PreToolUse": []object{{
		"matcher": "Bash", "hooks": []object{{"type": "command", "command": hook, "args": []string{"hook"}}}}}}})
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "dontAsk",
		"--effort", s.Effort, "--tools", strings.Join(tools, ","), "--allowedTools"}
	return append(append(args, allowed...), "--settings", string(settings), "--strict-mcp-config",
		"--disable-slash-commands", "--setting-sources", "user")
}

const workerRules = `## How to work

- Read a file before you change it, and change only what the task needs.
- Make small edits with Edit; use Write only for a new file.
- Do not change the tests unless the task says so.
- Do not commit, and run no git command but ` + "`git status` and `git diff`" + `.
- Run the test command after your changes. It may wait in a queue first. When the tests pass, stop.
- If you cannot finish, stop and say what blocked you instead of guessing.
- End with a short summary: what you changed, in which files, and the test result.
`

// Prompt is the brief with the commands the agent may run and how to work.
func (s Spec) Prompt() string {
	var b strings.Builder
	b.WriteString(strings.TrimRight(s.Brief, " \r\n\t"))
	b.WriteString("\n\n## Commands you can run\n\nFrom the worktree folder, only these; any other command is refused:\n\n")
	for _, c := range s.Commands() {
		if p, ok := strings.CutSuffix(c, ":*"); ok {
			fmt.Fprintf(&b, "- `%s` followed by any arguments\n", p)
		} else {
			fmt.Fprintf(&b, "- `%s`\n", c)
		}
	}
	return b.String() + "\n" + workerRules
}

// Names of the variables that tell the hook and the queue about the agent.
const (
	JobVar   = "PAPERCRANE_AGENT"          // the agent's job
	AllowVar = "PAPERCRANE_AGENT_COMMANDS" // what it may run, as JSON
)

// secret matches the names of variables that probably hold one.
var secret = regexp.MustCompile(`(?i)(^|_)(TOKEN|SECRET|PASSWORD|PASSWD|PASS|PAT|CREDENTIALS?|(API|ACCESS|PRIVATE|SECRET|AUTH)_?KEY)S?(_|$)|^OTEL_`)

// Env points the CLI at Strata. It leaves out what belongs to the chat that asked,
// and secrets, because the model decides what runs.
func (s Spec) Env(environ []string, m Model, job string) []string {
	var env []string
	for _, e := range environ {
		k, _, _ := strings.Cut(strings.ToUpper(e), "=")
		if strings.HasPrefix(k, "ANTHROPIC") || strings.HasPrefix(k, "CLAUDE") && k != "CLAUDE_CODE_GIT_BASH_PATH" ||
			k == "API_TIMEOUT_MS" || k == "PAPERCRANE_JOB" ||
			k == "PAPERCRANE_FIRST" || k == "PAPERCRANE_FRESH" || k == "PAPERCRANE_QUIET" || secret.MatchString(k) {
			continue
		}
		env = append(env, e)
	}
	allow, _ := json.Marshal(s.Commands())
	n, long := strconv.Itoa(m.Context), strconv.Itoa(int(day.Milliseconds()))
	return append(env, "CLAUDE_CONFIG_DIR="+s.Config,
		"ANTHROPIC_BASE_URL="+s.URL, "ANTHROPIC_AUTH_TOKEN=strata", "ANTHROPIC_MODEL="+m.Name,
		"ANTHROPIC_DEFAULT_OPUS_MODEL="+m.Name, "ANTHROPIC_DEFAULT_SONNET_MODEL="+m.Name,
		"ANTHROPIC_DEFAULT_HAIKU_MODEL="+m.Name, "CLAUDE_CODE_SUBAGENT_MODEL="+m.Name,
		"CLAUDE_CODE_MAX_CONTEXT_TOKENS="+n, "CLAUDE_CODE_AUTO_COMPACT_WINDOW="+n,
		"CLAUDE_CODE_MAX_OUTPUT_TOKENS=16000", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"CLAUDE_CODE_ATTRIBUTION_HEADER=0", "API_TIMEOUT_MS=1800000",
		// Its tests may wait in the queue for a long time.
		"BASH_DEFAULT_TIMEOUT_MS="+long, "BASH_MAX_TIMEOUT_MS="+long,
		JobVar+"="+job, AllowVar+"="+string(allow))
}

// Inside returns the job of the agent that this process belongs to, or 0.
func Inside() int {
	n, _ := strconv.Atoi(os.Getenv(JobVar))
	return max(0, n)
}

var shellSigns = regexp.MustCompile("[;&|<>`$()\\r\\n]")

// Allowed reports whether the agent that this process belongs to may run a command.
func Allowed(command string) bool {
	var list []string
	json.Unmarshal([]byte(os.Getenv(AllowVar)), &list)
	command = strings.TrimSpace(command)
	return slices.ContainsFunc(list, func(c string) bool {
		p, open := strings.CutSuffix(c, ":*")
		rest, ok := strings.CutPrefix(command, p)
		return ok && (rest == "" || open && strings.HasPrefix(rest, " ") && !shellSigns.MatchString(rest))
	})
}

type stamp struct {
	size int64
	at   time.Time
}

// files notes the size and time of every file but those of Git. Unlike git
// status, it also sees ignored files and files that had changed before.
func files(root string) map[string]stamp {
	all := map[string]stamp{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if i, err := d.Info(); err == nil {
			rel, _ := filepath.Rel(root, p)
			all[filepath.ToSlash(rel)] = stamp{i.Size(), i.ModTime()}
		}
		return nil
	})
	return all
}

func changed(before, after map[string]stamp) (list []string) {
	for p, a := range after {
		if b, ok := before[p]; !ok || b.size != a.size || !b.at.Equal(a.at) {
			list = append(list, p)
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			list = append(list, p)
		}
	}
	slices.Sort(list)
	return list
}

// Run does the work and writes to log what the agent says and does.
func Run(s Spec, hook, job string, log io.Writer) (res Result) {
	start := time.Now()
	defer func() { res.Seconds = int(time.Since(start).Seconds()) }()
	m, err := Look(s.URL)
	if err != nil {
		return Result{Status: "unavailable", Summary: err.Error()}
	}
	if err := s.Check(); err != nil {
		return Result{Status: "failed", Summary: err.Error()}
	}
	if err := os.MkdirAll(s.Config, 0o700); err != nil {
		return Result{Status: "failed", Summary: err.Error()}
	}
	before := files(s.Worktree)
	ctx, stop := context.WithCancel(context.Background())
	if s.Minutes > 0 {
		ctx, stop = context.WithTimeout(ctx, time.Duration(s.Minutes*float64(time.Minute)))
	}
	defer stop()
	cmd := exec.CommandContext(ctx, s.CLI, s.Args(hook)...)
	cmd.Dir, cmd.Env = s.Worktree, s.Env(os.Environ(), m, job)
	cmd.Stdin = strings.NewReader(s.Prompt())
	// What the CLI started may hold its output open. It ends with this job.
	cmd.WaitDelay = 5 * time.Second
	var errs tail
	r, w := io.Pipe()
	cmd.Stdout, cmd.Stderr = w, &errs
	fmt.Fprintf(log, "%s, context %d, effort %s, in %s\n\n", m.Name, m.Context, s.Effort, s.Worktree)
	read := make(chan *event)
	go func() { read <- follow(r, log) }()
	err = cmd.Run()
	w.Close()
	last := <-read
	res.Changed = changed(before, files(s.Worktree))
	switch {
	case ctx.Err() == context.DeadlineExceeded:
		res.Status, res.Summary = "timeout", fmt.Sprintf("Stopped after %g minutes.", s.Minutes)
	case last == nil:
		res.Status, res.Summary = "failed", strings.TrimSpace("The CLI gave no result. "+string(errs))
		if err != nil {
			res.Summary += " (" + err.Error() + ")"
		}
	default:
		res.Status, res.Summary, res.Turns = "done", last.Result, last.Turns
		for _, d := range last.Denials {
			res.Denied = append(res.Denied, d.Tool)
		}
		if last.IsError || err != nil && !errors.Is(err, exec.ErrWaitDelay) {
			res.Status = "failed"
		}
	}
	return res
}

// tail keeps the end of what is written to it.
type tail []byte

func (t *tail) Write(p []byte) (int, error) {
	*t = append(*t, p...)
	if n := len(*t) - 2000; n > 0 {
		*t = append(tail(nil), (*t)[n:]...)
	}
	return len(p), nil
}

// event is one line of the CLI's stream.
type event struct {
	Type    string `json:"type"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Result  string `json:"result"`
	IsError bool   `json:"is_error"`
	Turns   int    `json:"num_turns"`
	Denials []struct {
		Tool string `json:"tool_name"`
	} `json:"permission_denials"`
}

// follow turns the stream into a readable log and returns its result.
func follow(r io.Reader, log io.Writer) (last *event) {
	in := bufio.NewReader(r)
	for {
		line, err := in.ReadBytes('\n')
		var e event
		if len(bytes.TrimSpace(line)) > 0 {
			if json.Unmarshal(line, &e) != nil {
				log.Write(line) // not part of the stream, so perhaps a warning
			} else if e.Type == "result" {
				last = &e
			} else {
				e.tell(log)
			}
		}
		if err != nil {
			return last
		}
	}
}

func (e *event) tell(log io.Writer) {
	var parts []struct {
		Type    string         `json:"type"`
		Text    string         `json:"text"`
		Name    string         `json:"name"`
		Input   map[string]any `json:"input"`
		Content any            `json:"content"`
		IsError bool           `json:"is_error"`
	}
	json.Unmarshal(e.Message.Content, &parts)
	for _, p := range parts {
		switch {
		case p.Type == "text" && e.Type == "assistant":
			fmt.Fprintf(log, "%s\n\n", strings.TrimSpace(p.Text))
		case p.Type == "tool_use":
			about := ""
			for _, k := range []string{"command", "file_path", "pattern", "url", "path"} {
				if v, ok := p.Input[k].(string); ok {
					about = short(v, 300)
					break
				}
			}
			fmt.Fprintf(log, "> %s %s\n", p.Name, about)
		case p.Type == "tool_result" && p.IsError:
			text, ok := p.Content.(string)
			if !ok {
				b, _ := json.Marshal(p.Content)
				text = string(b)
			}
			fmt.Fprintf(log, "  refused or failed: %s\n", short(text, 300))
		}
	}
}

func short(s string, most int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > most {
		return string(r[:most]) + "…"
	}
	return s
}

// Title is what the work is about: the first line of the brief.
func (s Spec) Title() string {
	for _, l := range strings.Split(s.Brief, "\n") {
		if l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#")); l != "" {
			return short(l, 80)
		}
	}
	return "a piece of work"
}
