package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/deandalianis/papercrane/internal/config"
)

// chatTitle reads the title of a Claude Code chat from its transcript, or
// returns "". Claude Code repeats the title now and then, so the end of the file
// has the latest one. A title from the user wins over a made-up one.
func chatTitle(path string) string {
	if !filepath.IsAbs(path) || filepath.Ext(path) != ".jsonl" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	const part = 256 << 10
	for _, from := range []int64{max(0, st.Size()-part), 0} {
		b, _ := io.ReadAll(io.NewSectionReader(f, from, part))
		own, made := "", ""
		for _, l := range bytes.Split(b, []byte("\n")) {
			if !bytes.Contains(l, []byte(`-title"`)) {
				continue
			}
			var v struct{ Type, CustomTitle, AiTitle string }
			if json.Unmarshal(l, &v) != nil {
				continue
			}
			switch v.Type {
			case "custom-title":
				own = v.CustomTitle
			case "ai-title":
				made = v.AiTitle
			}
		}
		if own == "" {
			own = made
		}
		if own = strings.Join(strings.Fields(own), " "); own != "" {
			if r := []rune(own); len(r) > 100 {
				own = string(r[:99]) + "…"
			}
			return own
		}
	}
	return ""
}

const (
	idleCores = 0.05             // less than this is no work
	idleAgent = 30 * time.Minute // the same for an agent, which waits for its model
	idleLong  = 5 * time.Minute  // without work or output, before it is worth a hint
)

// hint says what is odd about a running job, or returns "". It is only a hint:
// nothing is stopped for it. The lock must be held.
func (s *Server) hint(j *Job, now time.Time) string {
	if j.State != Running || j.Frozen || s.budget.Focus {
		return "" // builds are slowed or stand still, so this says nothing
	}
	for _, c := range s.jobs {
		if c.Parent == j.ID {
			return "" // it waits for a build of its own
		}
	}
	long := idleLong
	if j.Strata {
		long = idleAgent
	}
	if d := now.Sub(j.busyAt); !j.busyAt.IsZero() && d >= long {
		return fmt.Sprintf("No CPU use and no output for %d min, so it may be stuck", int(d.Minutes()))
	}
	if most := longestRun(s.history, j); most > 0 && !j.Slowed && !j.Strata && j.ran(now) > max(2*most, most+2*time.Minute) {
		return fmt.Sprintf("Takes longer than usual: earlier runs took %s at most", about(most))
	}
	return ""
}

func about(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d s", int(d.Seconds()+0.5))
	}
	return fmt.Sprintf("%d min", int(d.Minutes()+0.5))
}

// longestRun is how long the longest of the last runs of the same command took,
// or 0 if there were too few.
func longestRun(history []*Job, j *Job) (most time.Duration) {
	n := 0
	for i := len(history) - 1; i >= 0 && n < usualRuns; i-- {
		h := history[i]
		if h.Command != j.Command || !config.Same(h.Main, j.Main) || h.State != Passed || h.Slowed {
			continue
		}
		n++
		most = max(most, h.ran(h.Ended))
	}
	if n < usualLeast {
		return 0
	}
	return most
}

// unpause ends a pause whose time is over. The lock must be held.
func (s *Server) unpause(now time.Time) {
	if !s.cfg.Paused || s.cfg.PausedUntil.IsZero() || now.Before(s.cfg.PausedUntil) {
		return
	}
	s.cfg.Paused, s.cfg.Frozen, s.cfg.PausedUntil = false, false, time.Time{}
	if s.cfgError == "" { // else the file has edits that must not be lost
		s.save()
	}
}
