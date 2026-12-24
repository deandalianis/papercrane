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

// Tree returns a fingerprint of everything git sees in the worktree of dir:
// the commit, edited files, new files, and ignored files such as .env. The
// answer is empty when it can't be sure.
func Tree(dir string) string {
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
		return ""
	}
	top := filepath.FromSlash(strings.TrimSpace(string(b)))
	head, ok := git(top, "rev-parse", "HEAD^{tree}")
	if !ok {
		return ""
	}
	status, ok := git(top, "status", "--porcelain=v2", "-z", "--untracked-files=all", "--ignored=matching")
	if !ok {
		return ""
	}
	h := sha256.New()
	h.Write(head)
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
				return "" // a changed submodule can't be read this way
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
				}
			} else if path.Base(p) == "node_modules" {
				for _, m := range []string{".package-lock.json", ".modules.yaml", ".yarn-state.yml", ".yarn-integrity"} {
					files = append(files, p+m)
				}
			}
		}
	}
	if len(files) > maxFiles {
		return ""
	}
	sort.Strings(files)
	var total int64
	for _, f := range files {
		n, ok := add(h, filepath.Join(top, filepath.FromSlash(f)), f)
		if total += n; !ok || total > maxBytes {
			return ""
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func add(h io.Writer, full, name string) (int64, bool) {
	st, err := os.Lstat(full)
	if os.IsNotExist(err) {
		fmt.Fprintf(h, "%q gone\n", name)
		return 0, true
	}
	if err != nil {
		return 0, false
	}
	switch {
	case st.Mode()&os.ModeSymlink != 0:
		to, err := os.Readlink(full)
		fmt.Fprintf(h, "%q link %q\n", name, to)
		return 0, err == nil
	case !st.Mode().IsRegular():
		return 0, false
	case st.Size() > bigFile:
		fmt.Fprintf(h, "%q big %d %d\n", name, st.Size(), st.ModTime().UnixNano())
		return 0, true
	}
	b, err := os.ReadFile(full)
	fmt.Fprintf(h, "%q %d %x\n", name, st.Mode().Perm()&0o111, sha256.Sum256(b))
	return int64(len(b)), err == nil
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
