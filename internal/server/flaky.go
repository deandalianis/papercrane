package server

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/deandalianis/papercrane/internal/config"
	"github.com/deandalianis/papercrane/internal/snap"
)

// failure is a check that failed on a known state of the code.
type failure struct {
	Job   int       `json:"job"`
	At    time.Time `json:"at"`
	Tests []string  `json:"tests,omitempty"`
	Dir   string    `json:"dir"`
	Run   snap.Run  `json:"run"`
}

// Flaky is a check that failed and then passed on the same code.
type Flaky struct {
	Main    string    `json:"main"`
	Project string    `json:"project"`
	Check   string    `json:"check"`
	Tests   []string  `json:"tests,omitempty"`
	Failed  int       `json:"failed"` // the last job that failed
	Passed  int       `json:"passed"` // and the one that then passed
	Count   int       `json:"count"`  // failures that a pass followed
	At      time.Time `json:"at"`
}

const (
	flakyDays = 14 // how long a flaky check stays on the list
	flakyMost = 50
)

const (
	checkUnknown = iota
	checkPassed
	checkFailed
	checkDoubt // it returned an error, perhaps only because a filter cut it off
)

// result tells how the check inside a job ended, whatever filters after it
// returned.
func (j *Job) result(code int, pipe []int) int {
	first := code
	if j.req.Shell == "bash" {
		if len(pipe) < 2 {
			return checkUnknown // the script ended early
		}
		first = pipe[1]
	}
	if first == 0 {
		if code == 0 {
			return checkPassed
		}
		return checkUnknown // a filter found nothing
	}
	switch first {
	case 75, 124, 125, 126, 127, 130, 137, 141, 143, 0xC000013A:
		return checkUnknown // it was stopped or never started
	}
	if j.req.Early {
		return checkDoubt
	}
	if j.Rule == "project-tests" && first != 1 {
		return checkUnknown // the tests couldn't be started
	}
	return checkFailed
}

// judge remembers how a check ended on this code and compares it with earlier
// runs. A failure withdraws every earlier pass on the same code. The lock must
// be held.
func (s *Server) judge(j *Job, result int, saw Status) {
	defer s.follow(j.Dir, saw.Run)
	if j.req.CheckKey == "" || result == checkUnknown {
		return
	}
	key := ""
	if saw.Run.Code != "" {
		key = snap.Join(j.req.CheckKey, saw.Run.Code)
	}
	if result != checkPassed {
		for k, p := range s.passes {
			if p.Check == j.req.CheckKey && p.Tree == saw.Before {
				delete(s.passes, k)
			}
		}
		if key != "" && result == checkFailed {
			s.fails[key] = failure{Job: j.ID, At: time.Now(), Tests: join(s.fails[key].Tests, j.Tests), Dir: j.Dir, Run: saw.Run}
		}
		s.savePasses()
		return
	}
	if f, ok := s.fails[key]; ok && key != "" {
		// In doubt, so it runs again next time too. It isn't flaky if something
		// was built or installed in between.
		if f.Run.Is != "" && f.Run.Is == saw.Run.Was {
			j.FlakyJob, j.Tests = f.Job, f.Tests
			s.addFlaky(j)
		}
		return
	}
	if j.req.ReuseKey != "" && saw.Before != "" && saw.Before == saw.After {
		now := time.Now()
		s.passes[snap.Join(j.req.ReuseKey, saw.Before)] = pass{Job: j.ID, At: now, Took: now.Sub(j.Started), Check: j.req.CheckKey, Tree: saw.Before}
		s.savePasses()
	}
}

// follow notes when a check wrote only what an earlier, failed one writes too,
// such as a report. That is no change to the setup it failed in.
func (s *Server) follow(dir string, r snap.Run) {
	moved := false
	for k, f := range s.fails {
		if r.Code != "" && f.Run.Is == r.Was && f.Run.Is != r.Is && f.Run.Code == r.Code && r.OnlyWrote(f.Run) && config.Same(f.Dir, dir) {
			f.Run.Is, moved = r.Is, true
			s.fails[k] = f
		}
	}
	if moved {
		s.savePasses()
	}
}

func (s *Server) addFlaky(j *Job) {
	what := j.Title
	if what == "" {
		what = j.Command
	}
	f := Flaky{Main: j.Main, Project: j.Project, Check: what, Tests: j.Tests, Failed: j.FlakyJob, Passed: j.ID, Count: 1, At: time.Now()}
	keep := []Flaky{}
	for _, o := range s.current() {
		if o.Check == f.Check && config.Same(o.Main, f.Main) {
			f.Tests, f.Count = join(o.Tests, f.Tests), o.Count
			if o.Failed != f.Failed {
				f.Count++
			}
			continue
		}
		keep = append(keep, o)
	}
	s.flaky = append([]Flaky{f}, keep[:min(len(keep), flakyMost-1)]...)
	config.WriteJSON(config.Path("flaky.json"), s.flaky)
}

// current leaves out flaky checks that haven't shown up for a while.
func (s *Server) current() []Flaky {
	out := []Flaky{}
	for _, f := range s.flaky {
		if time.Since(f.At) < flakyDays*24*time.Hour {
			out = append(out, f)
		}
	}
	return out
}

func (s *Server) savePasses() {
	for k, p := range s.passes {
		if time.Since(p.At) > 24*time.Hour {
			delete(s.passes, k)
		}
	}
	for k, f := range s.fails {
		if time.Since(f.At) > 24*time.Hour {
			delete(s.fails, k)
		}
	}
	config.WriteJSON(config.Path("passes.json"), s.passes)
	config.WriteJSON(config.Path("fails.json"), s.fails)
}

// Repeat finds an earlier pass of the same check on the same code.
func (s *Server) Repeat(key string) (pass, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.passes[key]
	if !ok || time.Since(p.At) > time.Duration(s.cfg.ReuseMinutes)*time.Minute {
		return p, false
	}
	if _, err := os.Stat(logPath(p.Job)); err != nil {
		return p, false
	}
	s.saved.Count++
	s.saved.Time += p.Took
	s.remember(ran{At: time.Now(), State: reused, Took: p.Took.Seconds()})
	config.WriteJSON(config.Path("saved.json"), s.saved)
	return p, true
}

// join adds the names of b that a doesn't have.
func join(a, b []string) []string {
	out := slices.Clone(a)
	for _, n := range b {
		if len(out) < 50 && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// Names lists a few names in a sentence, or says none if there are none.
func Names(list []string, most int, none string) string {
	if len(list) == 0 {
		return none
	}
	if n := len(list) - most; n > 0 {
		return strings.Join(list[:most], ", ") + fmt.Sprintf(" and %d more", n)
	}
	return strings.Join(list, ", ")
}
