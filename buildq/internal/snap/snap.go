// Package snap fingerprints the code in a git worktree, so buildq can tell
// whether anything changed since a test last passed.
package snap

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	maxFiles = 5000
	maxBytes = 200 << 20
	bigFile  = 1 << 20
)

// Files that tools rewrite on every run and that don't change a result.
var noise = regexp.MustCompile(`(?i)(\.log|\.tsbuildinfo|\.eslintcache|\.DS_Store|Thumbs\.db|\.pid|\.lock\.tmp)$`)

// Snapshot is the state of a worktree: its commit, and every edited, new or
// ignored file such as .env.
type Snapshot struct {
	head    string
	files   map[string]string // name to a description of its content
	ignored map[string]bool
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

// Code returns the fingerprint of the code that a run worked on, given what was
// there before and after it. It is empty if the code changed meanwhile. Ignored
// files that the run itself wrote, such as reports, don't count.
func Code(before, after *Snapshot) string {
	if before == nil || after == nil || before.head != after.head {
		return ""
	}
	same := map[string]string{}
	for _, s := range []*Snapshot{before, after} {
		for f := range s.files {
			was, is := before.files[f], after.files[f]
			if was == is {
				same[f] = is
			} else if !before.ignored[f] && !after.ignored[f] {
				return ""
			}
		}
	}
	return hash(before.head, same)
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
	s := &Snapshot{head: string(head), files: map[string]string{}, ignored: map[string]bool{}}
	var files []string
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
var envNoise = regexp.MustCompile(`(?i)^(CLAUDE|ANTHROPIC|BUILDQ|AI_AGENT|WT_|TERM|MSYS|TRACE|OTEL_|SSH_|SESSION|VSCODE|_=|SHLVL=|PWD=|OLDPWD=|COLUMNS=|LINES=|!|=)`)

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
