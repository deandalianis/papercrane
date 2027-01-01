package snap

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTreeNoticesEveryChange(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	d := t.TempDir()
	git := func(a ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, a...)...)
		c.Dir = d
		if b, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
	}
	write := func(n, s string) {
		p := filepath.Join(d, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o644)
	}
	if Tree(d) != "" {
		t.Fatal("a folder without git has no fingerprint")
	}
	git("init", "-q")
	write("a.txt", "1")
	write("with space.txt", "1")
	write(".gitignore", "node_modules/\n.env\n*.log\ndist/\n")
	git("add", "-A")
	git("commit", "-qm", "x")
	last := Tree(d)
	if last == "" || last != Tree(d) {
		t.Fatal("the same code must give the same fingerprint")
	}
	changed := func(what string, want bool, f func()) {
		t.Helper()
		f()
		now := Tree(d)
		if now == "" || (now != last) != want {
			t.Errorf("%s: changed=%v, want %v", what, now != last, want)
		}
		last = now
	}
	changed("edit", true, func() { write("a.txt", "2") })
	changed("second edit of the same size", true, func() { write("a.txt", "3") })
	changed("name with a space", true, func() { write("with space.txt", "2") })
	changed("staging", false, func() { git("add", "a.txt", "with space.txt") })
	changed("new file", true, func() { write("src/new.txt", "1") })
	changed("edit of the new file", true, func() { write("src/new.txt", "2") })
	changed("ignored .env", true, func() { write(".env", "KEY=1") })
	changed("edit of .env", true, func() { write(".env", "KEY=2") })
	changed("log file", false, func() { write("x.log", "1") })
	changed("build output", false, func() { write("dist/out.js", "1") })
	changed("installed packages", true, func() { write("node_modules/.package-lock.json", "{}") })
	changed("rename", true, func() { git("mv", "a.txt", "b.txt") })
	changed("delete", true, func() { os.Remove(filepath.Join(d, "b.txt")) })
}

func TestKeyIgnoresSessionNoise(t *testing.T) {
	a := Key([]string{"CI=1", "CLAUDE_SESSION=1", "PWD=/a", "BASH_MAX_TIMEOUT_MS=5", "API_TIMEOUT_MS=5"}, "x")
	if a != Key([]string{"PWD=/b", "CI=1"}, "x") {
		t.Error("session variables changed the key")
	}
	if a == Key([]string{"CI=2"}, "x") || a == Key([]string{"CI=1"}, "y") {
		t.Error("a real difference was missed")
	}
}

func TestSameCodeBetweenTwoRuns(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	var d string
	write := func(n, s string) {
		p := filepath.Join(d, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o644)
	}
	run := func(during func()) Run {
		before := Scan(d)
		during()
		return Compare(before, Scan(d))
	}
	report := func(s string) func() { return func() { write("report.out", s); write("cache/x", s) } }
	for _, c := range []struct {
		what    string
		first   func()
		between func()
		second  func()
		same    bool
	}{
		{"nothing changed", func() {}, func() {}, func() {}, true},
		{"each run writes a report", report("1"), func() {}, report("2"), true},
		{"a report that then stays the same", report("1"), func() {}, report("1"), true},
		{"another program writes the same report between them", report("1"), report("3"), report("2"), false},
		{"code edited between them", report("1"), func() { write("a.txt", "2") }, report("2"), false},
		{"code edited during the first", func() { write("a.txt", "2") }, func() {}, func() {}, false},
		{"code edited during the second", func() {}, func() {}, func() { write("a.txt", "2") }, false},
		{"a new .env", report("1"), func() { write(".env", "KEY=1") }, report("2"), false},
		{"a missing build made between them", report("1"), func() { write("dist/app.js", "x") }, report("2"), false},
		{"a build made in a folder that the runs write to", report("1"), func() { write("cache/app.js", "x") }, report("2"), false},
		{"a file deep in a build made again", report("1"), func() { write("dist/js/app.js", "new") }, report("2"), false},
		{"bytecode, which no one waits for", func() { write(".venv/lib/python3.13/site-packages/__pycache__/x.pyc", "1") }, func() { write(".venv/lib/python3.13/site-packages/__pycache__/x.pyc", "2") }, func() {}, true},
		{"a package installed into a large folder", func() {}, func() { write(".venv/lib/python3.13/site-packages/zoo/__init__.py", "x") }, func() {}, false},
		{"a package installed between them", report("1"), func() { write(".venv/lib/python3.13/site-packages/rich/__init__.py", "x") }, report("2"), false},
	} {
		d = t.TempDir()
		write("a.txt", "1")
		write("dist/js/app.js", "old")
		write(".venv/lib/python3.13/site-packages/pip/__init__.py", "x")
		if strings.Contains(c.what, "large") {
			for i := 0; i < 4000; i++ {
				write(fmt.Sprintf(".venv/lib/python3.13/site-packages/django/f%d.py", i), "")
			}
		}
		write(".gitignore", "*.out\n.env\ndist/\ncache/\n.venv/\n")
		for _, a := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}} {
			c := exec.Command("git", a...)
			c.Dir = d
			if b, err := c.CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, b)
			}
		}
		one := run(c.first)
		c.between()
		two := run(c.second)
		if got := one.Code != "" && one.Code == two.Code && one.Is == two.Was; got != c.same {
			t.Errorf("%s: same code %v, want %v", c.what, got, c.same)
		}
	}
	if Compare(nil, Scan(d)).Code != "" || Compare(Scan(d), nil).Code != "" {
		t.Error("no snapshot, no fingerprint")
	}
	first := run(report("1"))
	if other := run(report("2")); !other.OnlyWrote(first) || run(func() { write("dist/new.js", "x") }).OnlyWrote(first) {
		t.Errorf("a run that writes the same files must be told from one that builds: %+v", first)
	}
}
