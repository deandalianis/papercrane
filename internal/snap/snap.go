// Package snap fingerprints the code in a git worktree, so papercrane can tell
// whether anything changed since a test last passed.
package snap

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	maxFiles = 5000
	maxBytes = 200 << 20
	bigFile  = 1 << 20

	maxGlance = 60_000 // files in all ignored folders together
)

// Files that tools rewrite on every run and that don't change a result.
var noise = regexp.MustCompile(`(?i)(\.log|\.tsbuildinfo|\.eslintcache|\.DS_Store|Thumbs\.db|\.pid|\.lock\.tmp)$`)

// Snapshot is the state of a worktree: its commit, and every edited, new or
// ignored file such as .env.
type Snapshot struct {
	head    string
	files   map[string]string // name to a description of its content
	ignored map[string]bool
	folders map[string]string // ignored folders, by the files in them
	vague   bool              // the folders have too many files to look at
}

// Tree returns a fingerprint of everything git sees in the worktree of dir. The
// answer is empty when it can't be sure.
func Tree(dir string) string { return Scan(dir).Key() }

// Key is the fingerprint of the whole snapshot, or empty for none.
func (s *Snapshot) Key() string {
	if s == nil {
		return ""
	}
	return hash(s.head, s.files)
}

// Run is what one run of a check worked on.
type Run struct {
	// Code stands for the commit and every file that isn't ignored. It is empty
	// if any of that changed during the run.
	Code string `json:"code,omitempty"`
	// Ignored files and folders, such as builds and installed packages, before
	// and after the run. If one run's Is equals the next one's Was, nothing was
	// built or installed in between. Both are empty if that can't be known.
	Was string `json:"was,omitempty"`
	Is  string `json:"is,omitempty"`
	// The ignored files and folders that the run itself changed.
	Wrote []string `json:"wrote,omitempty"`
}

// OnlyWrote reports whether a run changed no ignored files but those that an
// earlier one changes too, such as reports.
func (r Run) OnlyWrote(earlier Run) bool {
	for _, f := range r.Wrote {
		if !slices.Contains(earlier.Wrote, f) {
			return false
		}
	}
	return true
}

// Compare sums up a run from the state of the worktree before and after it.
func Compare(before, after *Snapshot) Run {
	if before == nil || after == nil {
		return Run{}
	}
	part := func(s *Snapshot, ignored bool) map[string]string {
		out := map[string]string{}
		for f, what := range s.files {
			if s.ignored[f] == ignored {
				out[f] = what
			}
		}
		if ignored {
			maps.Copy(out, s.folders)
		}
		return out
	}
	r := Run{Code: hash(before.head, part(before, false))}
	if r.Code != hash(after.head, part(after, false)) {
		return Run{}
	}
	if before.vague || after.vague {
		return r // too much to look at, so nobody can say that nothing changed
	}
	was, is := part(before, true), part(after, true)
	r.Was, r.Is = hash("", was), hash("", is)
	for _, m := range []map[string]string{was, is} {
		for f := range m {
			if was[f] != is[f] && !slices.Contains(r.Wrote, f) && len(r.Wrote) < 200 {
				r.Wrote = append(r.Wrote, f)
			}
		}
	}
	return r
}

func hash(head string, files map[string]string) string {
	names := make([]string, 0, len(files))
	for f := range files {
		names = append(names, f)
	}
	sort.Strings(names)
	h := sha256.New()
	io.WriteString(h, head)
	for _, f := range names {
		fmt.Fprintf(h, "%q %s\n", f, files[f])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Scan reads the worktree of dir. The answer is nil when it can't be sure.
func Scan(dir string) *Snapshot {
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	git := func(in string, a ...string) ([]byte, bool) {
		c := exec.CommandContext(ctx, "git", a...)
		c.Dir = in
		// Never take the index lock: agents may be using git right now.
		c.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
		b, err := c.Output()
		return b, err == nil
	}
	b, ok := git(dir, "rev-parse", "--show-toplevel")
	if !ok {
		return nil
	}
	top := filepath.FromSlash(strings.TrimSpace(string(b)))
	head, ok := git(top, "rev-parse", "HEAD^{tree}")
	if !ok {
		return nil
	}
	status, ok := git(top, "status", "--porcelain=v2", "-z", "--untracked-files=all", "--ignored=matching")
	if !ok {
		return nil
	}
	s := &Snapshot{head: string(head), files: map[string]string{}, ignored: map[string]bool{}, folders: map[string]string{}}
	var files []string
	left := maxGlance
	entries := strings.Split(string(status), "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 3 {
			continue
		}
		fields := map[byte]int{'1': 9, '2': 10, 'u': 11}[e[0]]
		switch e[0] {
		case '1', '2', 'u':
			f := strings.SplitN(e, " ", fields)
			if len(f) < fields || (f[2][0] == 'S' && f[2] != "S...") {
				return nil // a changed submodule can't be read this way
			}
			// The staged state doesn't matter, only the file on disk.
			files = append(files, f[fields-1])
			if e[0] == '2' {
				i++ // the old name of a renamed file
				if i < len(entries) {
					files = append(files, entries[i])
				}
			}
		case '?':
			files = append(files, e[2:])
		case '!':
			p := e[2:]
			if !strings.HasSuffix(p, "/") {
				if !noise.MatchString(p) {
					files = append(files, p)
					s.ignored[p] = true
				}
			} else if path.Base(p) == "node_modules" {
				for _, m := range []string{".package-lock.json", ".modules.yaml", ".yarn-state.yml", ".yarn-integrity"} {
					files = append(files, p+m)
				}
			} else if !caches.MatchString(p) && !s.vague {
				s.folders[p] = glance(filepath.Join(top, filepath.FromSlash(p)), &left)
				s.vague = left < 0
			}
		}
	}
	if len(files) > maxFiles {
		return nil
	}
	var total int64
	for _, f := range files {
		what, n, ok := describe(filepath.Join(top, filepath.FromSlash(f)))
		if total += n; !ok || total > maxBytes {
			return nil
		}
		s.files[f] = what
	}
	return s
}

// Folders that only make the next run faster.
var caches = regexp.MustCompile(`(^|/)(__pycache__|\.(pytest|mypy|ruff)_cache)/$`)

// glance sums up an ignored folder from the names, sizes and times of the files
// in it. It counts them off left and stops when that runs out.
func glance(dir string, left *int) string {
	h := sha256.New()
	filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if *left--; *left < 0 {
			return fs.SkipAll
		}
		if err != nil {
			return nil // it can't be read, by a test either
		}
		name := filepath.ToSlash(p[len(dir):])
		if e.IsDir() {
			if caches.MatchString(name + "/") {
				return fs.SkipDir
			}
			fmt.Fprintf(h, "%q\n", name)
		} else if i, err := e.Info(); err == nil {
			fmt.Fprintf(h, "%q %d %d\n", name, i.Size(), i.ModTime().UnixNano())
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))
}

// describe sums up a file's content, and says how much of it was read.
func describe(full string) (string, int64, bool) {
	st, err := os.Lstat(full)
	if os.IsNotExist(err) {
		return "gone", 0, true
	}
	if err != nil {
		return "", 0, false
	}
	switch {
	case st.Mode()&os.ModeSymlink != 0:
		to, err := os.Readlink(full)
		return fmt.Sprintf("link %q", to), 0, err == nil
	case !st.Mode().IsRegular():
		return "", 0, false
	case st.Size() > bigFile:
		return fmt.Sprintf("big %d %d", st.Size(), st.ModTime().UnixNano()), 0, true
	}
	b, err := os.ReadFile(full)
	return fmt.Sprintf("%d %x", st.Mode().Perm()&0o111, sha256.Sum256(b)), int64(len(b)), err == nil
}

// Session variables that differ between runs but don't change a result.
var envNoise = regexp.MustCompile(`(?i)^(CLAUDE|ANTHROPIC|PAPERCRANE|AI_AGENT|WT_|TERM|MSYS|TRACE|OTEL_|SSH_|SESSION|VSCODE|_=|SHLVL=|BASH_(DEFAULT|MAX)_TIMEOUT_MS=|API_TIMEOUT_MS=|PWD=|OLDPWD=|COLUMNS=|LINES=|!|=)`)

// Key identifies a command, where it runs and the environment it sees.
func Key(env []string, parts ...string) string {
	keep := []string{}
	for _, e := range env {
		if !envNoise.MatchString(e) {
			keep = append(keep, e)
		}
	}
	sort.Strings(keep)
	var b bytes.Buffer
	for _, s := range append(parts, keep...) {
		fmt.Fprintf(&b, "%q\n", s)
	}
	return Join(b.String())
}

// Join hashes strings into one key.
func Join(parts ...string) string {
	s := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(s[:])
}
