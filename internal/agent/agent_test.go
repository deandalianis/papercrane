package agent

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func strata(t *testing.T, body string) string {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
	t.Cleanup(s.Close)
	return s.URL
}

func TestLook(t *testing.T) {
	for body, want := range map[string]Model{
		`{"data":[{"id":"a","status":{"value":"unloaded"}},{"id":"b","status":{"value":"loaded"},"meta":{"n_ctx":65536}}]}`: {"b", 65536},
		`{"data":[{"id":"c","context_length":8192,"meta":{"n_ctx":1}}]}`:                                                    {"c", 8192},
		`{"data":[{"id":"d"}]}`:                               {"d", defaultContext},
		`{"data":[{"id":"a","status":{"value":"unloaded"}}]}`: {},
		`{"data":[]}`:    {},
		`<h1>hello</h1>`: {},
	} {
		if m, err := Look(strata(t, body)); m != want || (err == nil) != (want.Name != "") {
			t.Errorf("%s: got %+v, %v", body, m, err)
		}
	}
	if _, err := Look("http://127.0.0.1:1"); err == nil {
		t.Error("nothing answers there")
	}
}

func TestURL(t *testing.T) {
	for in, want := range map[string]string{"": defaultURL, "http://x:1/v1/": "http://x:1", " http://x:1 ": "http://x:1"} {
		t.Setenv("STRATA_BASE_URL", in)
		if got := URL(); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
}

func spec(t *testing.T) Spec {
	return Spec{Worktree: t.TempDir(), Brief: "# Add a cart\n\nDo it.\n", Test: "run tests", Effort: "medium", Config: filepath.Join(t.TempDir(), "c")}
}

func TestCheck(t *testing.T) {
	s := spec(t)
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*Spec){
		"no brief":    func(s *Spec) { s.Brief = " \n" },
		"no test":     func(s *Spec) { s.Test = "" },
		"effort":      func(s *Spec) { s.Effort = "huge" },
		"no worktree": func(s *Spec) { s.Worktree += "x" },
		"limit":       func(s *Spec) { s.Minutes = -1 },
		"star":        func(s *Spec) { s.Allow = []string{"prettier src/*.ts"} },
	} {
		b := s
		if edit(&b); b.Check() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	os.MkdirAll(s.Config, 0o700)
	for text, ok := range map[string]bool{`{"theme":"dark"}`: true, `{"permissions":{"allow":["Bash"]}}`: false, `{"hooks":{}}`: false, `{oops`: false} {
		os.WriteFile(filepath.Join(s.Config, "settings.json"), []byte(text), 0o600)
		if (s.Check() == nil) != ok {
			t.Errorf("%s: accepted is %v", text, !ok)
		}
	}
}

func TestArgsLimitTheTools(t *testing.T) {
	s := spec(t)
	s.Allow = []string{"npm run format", "npm test:*", "run tests"}
	a := s.Args("C:/x/papercrane.exe")
	from, to := slices.Index(a, "--allowedTools")+1, slices.Index(a, "--settings")
	want := []string{"Read(./**)", "Edit(./**)", "Write(./**)", "Bash(run tests)", "Bash(npm run format)", "Bash(npm test:*)", "Bash(git status)", "Bash(git diff)"}
	if !slices.Equal(a[from:to], want) {
		t.Errorf("allowed %q", a[from:to])
	}
	if i := slices.Index(a, "--tools"); a[i+1] != "Read,Glob,Grep,Edit,Write,Bash" {
		t.Errorf("tools %q", a[i+1])
	}
	if !json.Valid([]byte(a[to+1])) || !strings.Contains(a[to+1], `"args":["hook"]`) {
		t.Errorf("settings %s", a[to+1])
	}
	s.Domains = []string{"go.dev"}
	if a := strings.Join(s.Args("x"), " "); !strings.Contains(a, "Bash,WebFetch ") || !strings.Contains(a, "WebFetch(domain:go.dev)") {
		t.Error(a)
	}
	p := s.Prompt()
	for _, w := range []string{"Do it.\n\n## Commands", "- `run tests`\n", "- `npm test` followed by any arguments", "Do not commit"} {
		if !strings.Contains(p, w) {
			t.Errorf("%q is missing in\n%s", w, p)
		}
	}
	if s.Title() != "Add a cart" {
		t.Errorf("title %q", s.Title())
	}
}

func TestEnvPassesNothingOfTheChat(t *testing.T) {
	s := spec(t)
	s.URL = "http://x"
	env := s.Env([]string{"PATH=p", "ANTHROPIC_API_KEY=secret", "claude_code_x=1", "CLAUDE_CODE_GIT_BASH_PATH=b", "PAPERCRANE_JOB=7", "PAPERCRANE_FIRST=1", "PAPERCRANE_FRESH=1", "PAPERCRANE_QUIET=1", "PAPERCRANE_HOME=h",
		"GH_TOKEN=secret", "AWS_BEARER_TOKEN_BEDROCK=secret", "AWS_SECRET_ACCESS_KEY=secret", "OPENAI_API_KEY=secret", "DB_PASSWORD=secret", "OTEL_EXPORTER_OTLP_HEADERS=secret", "MONKEY=m", "PASSAGE=p"}, Model{"m", 1000}, "7")
	all := "\n" + strings.Join(env, "\n") + "\n"
	for _, w := range []string{"PATH=p", "CLAUDE_CODE_GIT_BASH_PATH=b", "PAPERCRANE_HOME=h", "MONKEY=m", "PASSAGE=p", "PAPERCRANE_AGENT=7", "ANTHROPIC_BASE_URL=http://x", "CLAUDE_CODE_MAX_CONTEXT_TOKENS=1000"} {
		if !strings.Contains(all, "\n"+w+"\n") {
			t.Errorf("%s is missing", w)
		}
	}
	for _, w := range []string{"secret", "claude_code_x", "PAPERCRANE_JOB", "PAPERCRANE_FIRST", "PAPERCRANE_FRESH", "PAPERCRANE_QUIET"} {
		if strings.Contains(all, w) {
			t.Errorf("%s was passed on", w)
		}
	}
}

func TestAllowed(t *testing.T) {
	t.Setenv(AllowVar, `["npm test:*","bash run.sh"]`)
	for c, want := range map[string]bool{
		"npm test": true, " npm test a b ": true, "bash run.sh": true,
		"npm testing": false, "bash run.sh x": false, "npm test; rm -rf /": false, "npm test $(x)": false,
		"npm test a && b": false, "npm test\nrm x": false, "npm run build": false, "": false,
	} {
		if Allowed(c) != want {
			t.Errorf("%q: allowed is %v", c, !want)
		}
	}
	t.Setenv(AllowVar, "")
	if Allowed("npm test") {
		t.Error("allowed without a list")
	}
}

func TestChanged(t *testing.T) {
	d := t.TempDir()
	put := func(n, text string) {
		p := filepath.Join(d, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o600)
	}
	put("same", "1")
	put("old", "1")
	put("gone", "1")
	put(".git/x", "1")
	before := files(d)
	time.Sleep(20 * time.Millisecond)
	put("old", "2")
	put("a/new", "1")
	put(".git/x", "22")
	os.Remove(filepath.Join(d, "gone"))
	if got := changed(before, files(d)); !slices.Equal(got, []string{"a/new", "gone", "old"}) {
		t.Errorf("got %q", got)
	}
}

func TestFollowMakesAReadableLog(t *testing.T) {
	in := `{"type":"system","subtype":"init"}
{"type":"assistant","message":{"content":[{"type":"text","text":"I'll look."},{"type":"tool_use","name":"Bash","input":{"command":"npm  test"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","is_error":true,"content":"not allowed"}]}}
{"type":"user","message":{"content":"plain"}}
a warning
{"type":"result","result":"Done.","num_turns":3,"permission_denials":[{"tool_name":"Bash"}]}`
	var log bytes.Buffer
	last := follow(strings.NewReader(in), &log)
	if last == nil || last.Result != "Done." || last.Turns != 3 || len(last.Denials) != 1 {
		t.Fatalf("got %+v", last)
	}
	if want := "I'll look.\n\n> Bash npm test\n  refused or failed: not allowed\na warning\n"; log.String() != want {
		t.Errorf("got %q", log.String())
	}
	if follow(strings.NewReader(""), &log) != nil {
		t.Error("a result from nothing")
	}
}

func TestResultIsOneLine(t *testing.T) {
	l := Result{Status: "done", Summary: "a\nb <c>"}.Line()
	if strings.Contains(l, "\n") || !strings.Contains(l, `"changed_files":[]`) || !strings.Contains(l, "<c>") {
		t.Error(l)
	}
}
