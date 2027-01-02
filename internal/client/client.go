// Package client talks to the papercrane service and runs queued commands.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/deandalianis/papercrane/internal/agent"
	"github.com/deandalianis/papercrane/internal/config"
	"github.com/deandalianis/papercrane/internal/proc"
	"github.com/deandalianis/papercrane/internal/rules"
	"github.com/deandalianis/papercrane/internal/server"
	"github.com/deandalianis/papercrane/internal/snap"
)

// StillGoing is the exit code for "not finished yet, ask again".
const StillGoing = 75

// Client is a connection to the service.
type Client struct {
	base, token string
	http        *http.Client
}

// Exe returns the path of this program.
func Exe() string {
	e, err := os.Executable()
	if err != nil {
		return os.Args[0]
	}
	return e
}

func dial() (*Client, error) {
	cfg, _ := config.Load(config.Default(16))
	token, err := server.Token()
	if err != nil {
		return nil, err
	}
	c := &Client{base: fmt.Sprintf("http://127.0.0.1:%d", cfg.Port), token: token,
		http: &http.Client{Transport: &http.Transport{Proxy: nil}}}
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	q, _ := http.NewRequestWithContext(ctx, "GET", c.base+"/healthz", nil)
	r, err := c.http.Do(q)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(r.Body, 100))
	if !strings.HasPrefix(string(b), "papercrane ") {
		return nil, fmt.Errorf("port %d is used by another program; set another port in %s", cfg.Port, config.Path("config.json"))
	}
	return c, nil
}

// Connect finds the service, starting it if needed.
func Connect(start bool) (*Client, error) {
	c, err := dial()
	if err == nil || !start {
		return c, err
	}
	if err := proc.StartDetached(func() *exec.Cmd {
		cmd := exec.Command(Exe(), "serve")
		cmd.Dir = config.Home()
		return cmd
	}); err != nil {
		return nil, err
	}
	for i := 0; i < 50; i++ {
		time.Sleep(100 * time.Millisecond)
		if c, err = dial(); err == nil {
			return c, nil
		}
	}
	return nil, fmt.Errorf("the papercrane service didn't start: %w", err)
}

// Call sends a request and decodes the JSON answer.
func (c *Client) Call(method, path string, in, out any) error {
	var b bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&b).Encode(in); err != nil {
			return err
		}
	}
	q, err := http.NewRequest(method, c.base+path, &b)
	if err != nil {
		return err
	}
	q.Header.Set("Authorization", "Bearer "+c.token)
	r, err := c.http.Do(q)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if r.StatusCode == http.StatusUnauthorized {
		return errors.New("the running service was started with other settings or by another user; stop that one first")
	}
	if r.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return errors.New(strings.TrimSpace(string(data)))
	}
	if out == nil {
		return nil
	}
	if s, ok := out.(*string); ok {
		*s = string(data)
		return nil
	}
	return json.Unmarshal(data, out)
}

// Ticket carries a command from the hook to `papercrane run`.
type Ticket struct {
	Command    string            `json:"command"`
	Argv       []string          `json:"argv,omitempty"`
	Shell      string            `json:"shell"`
	Rule       string            `json:"rule"`
	CPU        float64           `json:"cpu"`
	RAMGB      float64           `json:"ram_gb"`
	Env        map[string]string `json:"env,omitempty"`
	Share      bool              `json:"share,omitempty"`
	Reuse      bool              `json:"reuse,omitempty"`
	Limit      int               `json:"limit_minutes,omitempty"`
	First      bool              `json:"first,omitempty"`
	Quiet      bool              `json:"quiet,omitempty"`
	HoldSecond int               `json:"hold_seconds"` // 0 waits until the end
	Session    string            `json:"session,omitempty"`
	Agent      string            `json:"agent,omitempty"`
	Chat       string            `json:"chat,omitempty"` // the transcript of the chat
	Title      string            `json:"title,omitempty"`
	Check      string            `json:"check,omitempty"`
	Taps       []int             `json:"taps,omitempty"`
	Piped      bool              `json:"piped,omitempty"`
	Early      bool              `json:"early,omitempty"`
}

// TakeOptions reads what the environment asks of this one job, for scripts that
// call `papercrane run` themselves, and clears it, so that the job and whatever
// it starts don't inherit it. The hook reads the same words in front of a command.
func TakeOptions() (first, fresh, quiet bool) {
	take := func(name string) bool {
		v := os.Getenv(name)
		os.Unsetenv(name)
		return v == "1"
	}
	return take("PAPERCRANE_FIRST"), take("PAPERCRANE_FRESH"), take("PAPERCRANE_QUIET")
}

var ticketID = regexp.MustCompile(`^[0-9a-f]{12}$`)

// SaveTicket stores a ticket and drops ones older than a week.
func SaveTicket(id string, t Ticket) error {
	if old, err := os.ReadDir(config.Path("tickets")); err == nil {
		for _, e := range old {
			if i, err := e.Info(); err == nil && time.Since(i.ModTime()) > 7*24*time.Hour {
				os.Remove(config.Path("tickets", e.Name()))
			}
		}
	}
	return config.WriteJSON(config.Path("tickets", id+".json"), t)
}

// LoadTicket reads a ticket back.
func LoadTicket(id string) (Ticket, error) {
	var t Ticket
	if !ticketID.MatchString(id) {
		return t, errors.New("that isn't a valid ticket")
	}
	b, err := os.ReadFile(config.Path("tickets", id+".json"))
	if err != nil {
		return t, errors.New("this ticket has expired; run the original command again")
	}
	return t, json.Unmarshal(b, &t)
}

func say(format string, a ...any) { fmt.Fprintf(os.Stderr, "papercrane: "+format+"\n", a...) }

func shellPath(shell string) (string, error) {
	if shell == "powershell" {
		for _, n := range []string{"pwsh", "powershell"} {
			if p, err := exec.LookPath(n); err == nil {
				return p, nil
			}
		}
		return "", errors.New("PowerShell wasn't found")
	}
	if runtime.GOOS != "windows" {
		return exec.LookPath("bash")
	}
	// System32\bash.exe is WSL, not Git Bash, so it is never a candidate.
	list := []string{os.Getenv("CLAUDE_CODE_GIT_BASH_PATH")}
	for _, v := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
		list = append(list, filepath.Join(os.Getenv(v), "Git", "bin", "bash.exe"))
	}
	list = append(list, filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Git", "bin", "bash.exe"))
	if g, err := exec.LookPath("git"); err == nil {
		list = append(list, filepath.Join(filepath.Dir(filepath.Dir(g)), "bin", "bash.exe"))
	}
	for _, p := range list {
		if st, err := os.Stat(p); p != "" && err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("Git Bash wasn't found; set CLAUDE_CODE_GIT_BASH_PATH")
}

// shareKey names the exact code being tested, or is empty if there are local
// changes.
func shareKey(cwd string) string {
	git := func(a ...string) (string, bool) {
		c := exec.Command("git", a...)
		c.Dir = cwd
		b, err := c.Output()
		return strings.TrimSpace(string(b)), err == nil
	}
	head, ok := git("rev-parse", "HEAD")
	if !ok {
		return ""
	}
	if dirty, ok := git("status", "--porcelain"); !ok || dirty != "" {
		return ""
	}
	sub, ok := git("rev-parse", "--show-prefix")
	if !ok {
		return ""
	}
	return head + ":" + sub
}

// Run sends a command through the queue and returns its exit code. If the
// queue isn't reachable, the command runs directly.
func Run(t Ticket) int {
	cwd, err := os.Getwd()
	if err != nil {
		say("%v", err)
		return 1
	}
	if t.Shell == "argv" && runtime.GOOS == "windows" {
		// cmd finds .bat and .cmd files such as gradlew and npm.
		t.Argv = append([]string{"cmd", "/d", "/c"}, t.Argv...)
	}
	path := ""
	if t.Shell != "argv" {
		if path, err = shellPath(t.Shell); err != nil {
			say("%v", err)
			return 1
		}
	}
	if os.Getenv("PAPERCRANE_JOB") != "" { // already inside a queued job
		return direct(t, path)
	}
	c, err := Connect(true)
	if err != nil {
		say("the queue isn't available, running without it (%v)", err)
		return direct(t, path)
	}
	q := server.Submit{Command: t.Command, Shell: t.Shell, ShellPath: path, Argv: t.Argv, Cwd: cwd, Env: os.Environ(),
		RuleEnv: t.Env, Rule: t.Rule, CPU: t.CPU, RAMGB: t.RAMGB, Limit: t.Limit, First: t.First, Quiet: t.Quiet, Session: t.Session, Agent: t.Agent, Chat: t.Chat,
		Parent: agent.Inside(), Title: t.Title, Taps: t.Taps, Piped: t.Piped, Early: t.Early}
	if t.Share {
		q.ShareKey = shareKey(cwd)
	}
	if t.Check != "" {
		p := config.FindProject(cwd)
		key := func(command string) string {
			return snap.Key(q.Env, p.Worktree, cwd, t.Shell, path, command, fmt.Sprint(t.Env))
		}
		q.CheckKey = key("check " + t.Check)
		if t.Reuse {
			q.ReuseKey = key(t.Command)
		}
	}
	if q.ReuseKey != "" {
		if tree := snap.Tree(cwd); tree != "" && c.repeat(snap.Join(q.ReuseKey, tree)) {
			return 0
		}
	}
	return c.submit(t, q, path, 3)
}

// repeat prints an earlier pass if nothing has changed since.
func (c *Client) repeat(key string) bool {
	var a struct {
		Found        bool
		Job, Minutes int
	}
	if c.Call("POST", "/api/repeat", map[string]string{"key": key}, &a) != nil || !a.Found {
		return false
	}
	if server.CopyLog(os.Stdout, a.Job, false) != nil {
		return false
	}
	fmt.Printf("\npapercrane: this passed %d min ago as job %d and no code has changed since, so it wasn't run again.\nTo run it anyway, put PAPERCRANE_FRESH=1 in front of the command (PowerShell: $env:PAPERCRANE_FRESH=1; first).\n", a.Minutes, a.Job)
	return true
}

func (c *Client) submit(t Ticket, q server.Submit, path string, tries int) int {
	var a struct {
		ID     int  `json:"id"`
		Joined bool `json:"joined"`
	}
	if err := c.Call("POST", "/api/submit", q, &a); err != nil {
		say("the queue refused the job, running without it (%v)", err)
		return direct(t, path)
	}
	if a.Joined {
		say("the same command is already queued as job %d, sharing its result", a.ID)
	}
	// Whoever waits gets the output at the end, so that a failure can be cut
	// down to what matters. In the background it is shown as it comes.
	live := t.HoldSecond == 0
	code, last := c.follow(a.ID, t.HoldSecond, live)
	if last != nil && last.State == server.Lost && last.Started.IsZero() && tries > 0 {
		// The service restarted before this job began, so nothing has run yet.
		time.Sleep(3 * time.Second)
		if n, err := Connect(true); err == nil {
			return n.submit(t, q, path, tries-1)
		}
		say("the queue isn't available, running without it")
		return direct(t, path)
	}
	self := `"` + filepath.ToSlash(Exe()) + `"`
	if t.Shell == "powershell" {
		self = "& " + self
	}
	if last == nil { // lost contact
		if !live {
			soFar(a.ID, 50)
		}
		return code
	}
	if last.State == server.Queued || last.State == server.Running {
		if !live && last.State == server.Running {
			soFar(a.ID, 10)
		}
		stillGoing(last, fmt.Sprintf("%s wait %d", self, a.ID))
		return code
	}
	explain(last, self, live, 0)
	return code
}

// soFar shows the last lines of a job that hasn't finished.
func soFar(id, n int) {
	b, _ := server.Tail(id, 16<<10)
	lines := strings.Split(strings.TrimRight(string(b), "\r\n"), "\n")
	if text := strings.Join(lines[max(0, len(lines)-n):], "\n"); text != "" {
		fmt.Printf("%s\n", text)
	}
}

// explain prints a finished job: all of its output if it passed or is short,
// and otherwise what matters of it. seen means the output was shown before,
// and most, if set, is the most lines of a passing job to print. The answer
// says whether it already told how the job ended.
func explain(j *server.Job, self string, seen bool, most int) (told bool) {
	if j.Strata {
		fmt.Println(AgentResult(j).Line())
		return true
	}
	whole, text := server.Explain(j, fmt.Sprintf("%s log %d", self, j.ID), seen)
	switch {
	case whole && most > 0:
		b, _ := server.Tail(j.ID, 4<<20)
		lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
		if n := len(lines); n > most {
			fmt.Printf("[%d earlier lines left out; see: %s log %d]\n", n-most, self, j.ID)
			lines = lines[n-most:]
		}
		fmt.Println(strings.Join(lines, "\n"))
	case whole:
		server.CopyLog(os.Stdout, j.ID, false)
	}
	if text != "" {
		what := fmt.Sprintf("job %d failed with exit code %d.", j.ID, j.Exit)
		if j.Hidden != 0 {
			what = fmt.Sprintf("the build in job %d failed with exit code %d, although the pipe after it returned 0.", j.ID, j.Hidden)
		} else if j.Suspect {
			what = fmt.Sprintf("job %d returned 0, but output that a pipe cut off names failed tests.", j.ID)
		} else if j.State == server.Cancelled || j.State == server.Lost {
			what = fmt.Sprintf("job %d was stopped before it finished.", j.ID)
		}
		if !strings.HasPrefix(text, "Full log: ") {
			what += " What matters of its output:"
		}
		fmt.Printf("\npapercrane: %s\n\n%s", what, text)
	}
	if j.Noise != "" && (j.State == server.Passed || j.State == server.Failed) {
		say("%s", j.Noise)
	}
	if j.FlakyJob != 0 {
		say("this passed, but it failed as job %d on the same code, so %s may be flaky.", j.FlakyJob, server.Names(j.Tests, 5, "a test"))
	}
	switch {
	case j.State == server.Lost:
		say("job %d was lost: %s. Run the command again.", j.ID, j.Note)
		return true
	case j.State != server.Passed && j.State != server.Failed:
		say("job %d was %s: %s", j.ID, j.State, j.Note)
	case j.Note != "":
		say("%s", j.Note)
	}
	return text != ""
}

func stillGoing(j *server.Job, again string) {
	state := "still running"
	if j.Frozen {
		state = "paused by the user, and carries on once they resume"
	}
	if j.State == server.Queued {
		state = "still waiting in the queue"
		if j.Why != "" {
			state += " (" + j.Why + ")"
		}
	}
	fmt.Printf("\npapercrane: job %d is %s. This is not a failure and it keeps going on its own.\nDon't start it again. To get the result, run:\n  %s\n", j.ID, state, again)
	if j.Quiet && j.State == server.Queued {
		fmt.Println("It measures performance and may wait for hours. Run that command in the background, and go on with other work.")
	}
}

func direct(t Ticket, path string) int {
	args := t.Argv
	if t.Shell != "argv" {
		args = []string{path, "-c", t.Command}
		if t.Shell == "powershell" {
			f, err := os.CreateTemp("", "papercrane-*.ps1")
			if err != nil {
				say("%v", err)
				return 1
			}
			defer os.Remove(f.Name())
			f.WriteString("\ufeff" + t.Command + "\nif ($null -ne $LASTEXITCODE) { exit $LASTEXITCODE }\n")
			f.Close()
			args = []string{path, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", f.Name()}
		}
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return ExitCode(cmd.Run())
}

// ExitCode turns the result of exec.Cmd.Run into a process exit code.
func ExitCode(err error) int {
	var e *exec.ExitError
	if errors.As(err, &e) {
		if c := e.ExitCode(); c >= 0 {
			return c
		}
		return 1
	}
	if err != nil {
		say("%v", err)
		return 127
	}
	return 0
}

// reconnect finds the service after it went away. An update starts the new one
// by itself, so only a longer silence starts it from here.
func reconnect() (*Client, error) {
	for i := 0; i < 12; i++ {
		time.Sleep(500 * time.Millisecond)
		if c, err := Connect(false); err == nil {
			return c, nil
		}
	}
	return Connect(true)
}

// follow streams a job until it ends or hold seconds pass. If the service
// restarts, it goes on with the new one, which keeps waiting jobs.
func (c *Client) follow(id, hold int, output bool) (int, *server.Job) {
	ctx, stop := context.WithCancel(context.Background())
	if hold > 0 {
		ctx, stop = context.WithTimeout(context.Background(), time.Duration(hold)*time.Second)
	}
	defer stop()
	var last *server.Job
	told := false
	for tries := 0; ; tries++ {
		before := last
		code, done := c.stream(ctx, id, output && (last == nil || last.State == server.Queued), &last, &told)
		if done {
			return code, last
		}
		if ctx.Err() != nil {
			return StillGoing, last
		}
		if last != before {
			tries = 0
		}
		n, err := c, error(nil)
		if tries < 3 {
			n, err = reconnect()
		}
		if tries >= 3 || err != nil {
			say("lost contact with the queue while job %d was active, so it may not have finished. Run the command again.", id)
			return StillGoing, nil
		}
		c = n
	}
}

// stream reads the events of a job into last. done is false if it lost contact.
func (c *Client) stream(ctx context.Context, id int, output bool, last **server.Job, told *bool) (code int, done bool) {
	url := fmt.Sprintf("%s/api/jobs/%d/stream", c.base, id)
	if !output {
		url += "?output=0"
	}
	q, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	q.Header.Set("Authorization", "Bearer "+c.token)
	r, err := c.http.Do(q)
	if err == nil {
		defer r.Body.Close()
		if r.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(r.Body)
			if r.StatusCode == http.StatusNotFound && *last != nil && (*last).State == server.Queued {
				// The new service doesn't know it, so it never ran.
				(*last).State, (*last).Note = server.Lost, "papercrane restarted and lost it"
				return StillGoing, true
			}
			say("%s", strings.TrimSpace(string(b)))
			*last = nil
			return 1, true
		}
		dec := json.NewDecoder(r.Body)
		for {
			var e server.Event
			if err = dec.Decode(&e); err != nil {
				break
			}
			if len(e.Out) > 0 {
				os.Stdout.Write(e.Out)
			}
			if e.Job == nil {
				continue
			}
			*last = e.Job
			switch e.Job.State {
			case server.Queued:
				if !*told && e.Job.Why != "" {
					*told = true
					if e.Position > 0 {
						say("job %d is number %d in the queue: %s", id, e.Position, e.Job.Why)
					} else {
						say("job %d is waiting: %s", id, e.Job.Why)
					}
				}
			case server.Running:
			default:
				return e.Job.Exit, true
			}
		}
	}
	return StillGoing, false
}

// Wait blocks until a job ends, then prints the end of its log, or what
// matters of it if it failed.
func Wait(id, hold int) int {
	c, err := Connect(false)
	if err != nil { // perhaps it is just being updated
		c, err = reconnect()
	}
	if err != nil {
		say("the service isn't running (%v)", err)
		return 1
	}
	code, last := c.follow(id, hold, false)
	if last == nil {
		return code
	}
	if last.State == server.Queued || last.State == server.Running {
		stillGoing(last, "the same wait command again")
		return code
	}
	self := `"` + filepath.ToSlash(Exe()) + `"`
	if last.Shell == "powershell" {
		self = "& " + self
	}
	if !explain(last, self, false, 200) {
		fmt.Printf("papercrane: job %d %s with exit code %d\n", id, last.State, last.Exit)
	}
	return code
}

// Classify applies a project's rules to a command. quiet says that it was marked
// as one that measures performance.
func Classify(cfg config.Config, dir, cmd, shell string, quiet bool) (rules.Result, config.Project, error) {
	p := config.FindProject(dir)
	set, err := cfg.RulesFor(p)
	if err != nil {
		return rules.Result{}, p, err
	}
	look := (*rules.Set).Classify
	if quiet {
		look = (*rules.Set).Measure
	}
	r := look(set, cmd, shell)
	if r.Prefix != "" {
		// The build may run in another project than the one we started in.
		if q := config.FindProject(config.After(dir, r.Prefix)); q.Worktree != p.Worktree {
			if set, err := cfg.RulesFor(q); err == nil {
				if r2 := look(set, cmd, shell); r2.Heavy {
					return r2, q, nil
				}
			}
			return r, q, nil
		}
	}
	return r, p, nil
}
