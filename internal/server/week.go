package server

import (
	"bufio"
	"cmp"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/deandalianis/papercrane/internal/config"
)

// The history holds only the latest jobs, which can be a few hours. For the
// weekly summary every job leaves one short line in week.jsonl.

const (
	weekDays = 7
	weekKeep = 15 * 24 * time.Hour // this week and the one before
	weekMost = 10                  // rows in each list
	reused   = "reused"            // a check that wasn't run, because it had passed
	began    = "began"             // not a job: when this record began, always the first line
)

// ran is one finished job. Times are in seconds.
type ran struct {
	At      time.Time `json:"at"`
	Main    string    `json:"main,omitempty"`
	Project string    `json:"project,omitempty"`
	What    string    `json:"what,omitempty"`
	State   string    `json:"state"`
	Took    float64   `json:"took"`
	Waited  float64   `json:"waited,omitempty"`
	Tests   []string  `json:"tests,omitempty"` // that failed
}

// Week is what builds did in the last seven days, today included.
type Week struct {
	Since    time.Time `json:"since"` // when this record began
	From     time.Time `json:"from"`
	Total    Tally     `json:"total"`
	Before   *Tally    `json:"before,omitempty"` // the seven days before, if all of them are known
	Days     []Tally   `json:"days"`
	Projects []Tally   `json:"projects"` // by time
	Builds   []Tally   `json:"builds"`   // by time
	Failing  []Tally   `json:"failing"`  // by failures
	Tests    []Tally   `json:"tests"`    // that failed more than once
	Reused   Tally     `json:"reused"`   // checks that weren't run again
}

// Tally adds up jobs. Times are in seconds.
type Tally struct {
	Day     string  `json:"day,omitempty"` // 2006-01-02
	Main    string  `json:"main,omitempty"`
	Project string  `json:"project,omitempty"`
	What    string  `json:"what,omitempty"`
	Jobs    int     `json:"jobs"`
	Failed  int     `json:"failed"`
	Took    float64 `json:"took"`
	Waited  float64 `json:"waited"`
	Longest float64 `json:"longest,omitempty"`
}

func (t *Tally) add(r ran) {
	t.Jobs++
	if r.State == Failed {
		t.Failed++
	}
	t.Took += r.Took
	t.Waited += r.Waited
	t.Longest = max(t.Longest, r.Took)
}

var anyPath = regexp.MustCompile(`^([A-Za-z]:)?[\\/].*[^\\/]$`)

// brief drops options and quoted parts from a title, and folders in front of a
// script, so that the same build counts as one whatever tests it was told to run.
func brief(title string) string {
	var parts []string
	for _, part := range strings.Split(title, ", ") {
		var words []string
		for _, w := range strings.Fields(part) {
			if !strings.HasPrefix(w, "-") && !strings.ContainsAny(w, `"'`) && !strings.HasSuffix(w, "…") {
				if anyPath.MatchString(w) {
					w = w[strings.LastIndexAny(w, `/\\`)+1:]
				}
				words = append(words, w)
			}
		}
		if p := strings.Join(words, " "); p != "" && !slices.Contains(parts, p) {
			parts = append(parts, p)
		}
	}
	text := []rune(strings.Join(parts, ", "))
	if len(text) == 0 {
		text = []rune(strings.Join(strings.Fields(title), " "))
	}
	if len(text) > 80 {
		return string(text[:79]) + "…"
	}
	return string(text)
}

func ranOf(j *Job) (ran, bool) {
	if j.Started.IsZero() || j.Ended.IsZero() || j.Strata || j.State == Lost { // nobody knows when a lost one ended
		return ran{}, false
	}
	r := ran{At: j.Ended, Main: j.Main, Project: j.Project, What: brief(cmp.Or(j.Title, j.Command)), State: j.State,
		Took: j.Ended.Sub(j.Started).Seconds(), Waited: max(0, j.Started.Sub(j.Queued).Seconds())}
	if j.Hidden != 0 || j.Suspect {
		r.State = Failed
	}
	if r.State == Failed {
		r.Tests = j.Tests
	}
	return r, true
}

// loadWeek reads the lines of the last two weeks. The first time it starts with
// what the history still knows.
func (s *Server) loadWeek() {
	f, err := os.Open(config.Path("week.jsonl"))
	if err != nil {
		for _, j := range s.history {
			if r, ok := ranOf(j); ok {
				s.week = append(s.week, r)
			}
		}
		first := ran{At: time.Now(), State: began}
		for _, r := range s.week {
			if r.At.Before(first.At) {
				first.At = r.At
			}
		}
		s.week = append([]ran{first}, s.week...)
		s.trimWeek(time.Now())
		s.writeWeek()
		return
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var r ran
		if json.Unmarshal(sc.Bytes(), &r) == nil && !r.At.IsZero() {
			s.week = append(s.week, r)
		}
	}
	f.Close()
	if s.trimWeek(time.Now()) {
		s.writeWeek()
	}
}

// trimWeek drops lines that no summary needs any more.
func (s *Server) trimWeek(now time.Time) bool {
	n := len(s.week)
	s.week = slices.DeleteFunc(s.week, func(r ran) bool { return r.State != began && now.Sub(r.At) > weekKeep })
	return len(s.week) != n
}

func (s *Server) writeWeek() {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	for _, r := range s.week {
		enc.Encode(r)
	}
	config.WriteFile(config.Path("week.jsonl"), []byte(b.String()))
}

// remember adds a line. The lock must be held.
func (s *Server) remember(r ran) {
	s.week = append(s.week, r)
	if now := time.Now(); len(s.week) > 1 && now.Sub(s.week[1].At) > weekKeep+24*time.Hour { // about once a day
		s.trimWeek(now)
		s.writeWeek()
		return
	}
	if f, err := os.OpenFile(config.Path("week.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		json.NewEncoder(f).Encode(r)
		f.Close()
	}
}

// Week adds up the last seven days.
func (s *Server) Week() Week {
	s.mu.Lock()
	list := slices.Clone(s.week)
	s.mu.Unlock()
	return summary(list, time.Now())
}

func summary(list []ran, now time.Time) Week {
	now = now.Local()
	from := time.Date(now.Year(), now.Month(), now.Day()-weekDays+1, 0, 0, 0, 0, time.Local)
	before := from.AddDate(0, 0, -weekDays)
	w := Week{From: from, Since: now}
	days := map[string]*Tally{}
	for i := range weekDays {
		w.Days = append(w.Days, Tally{Day: from.AddDate(0, 0, i).Format(time.DateOnly)})
	}
	for i := range w.Days {
		days[w.Days[i].Day] = &w.Days[i]
	}
	var old Tally
	projects, builds, tests := map[string]*Tally{}, map[string]*Tally{}, map[string]*Tally{}
	in := func(m map[string]*Tally, r ran, what string) *Tally {
		k := strings.ToLower(r.Main) + "\x00" + what
		if m[k] == nil {
			m[k] = &Tally{Main: r.Main, Project: r.Project, What: what}
		}
		return m[k]
	}
	for _, r := range list {
		if r.At.Before(w.Since) {
			w.Since = r.At
		}
		switch {
		case r.State == began:
			continue
		case r.At.Before(before) || r.At.After(now):
			continue
		case r.At.Before(from):
			if r.State != reused {
				old.add(r)
			}
			continue
		case r.State == reused:
			w.Reused.add(r)
			continue
		}
		w.Total.add(r)
		if d := days[r.At.Local().Format(time.DateOnly)]; d != nil {
			d.add(r)
		}
		in(projects, r, "").add(r)
		in(builds, r, r.What).add(r)
		for _, t := range r.Tests {
			in(tests, r, t).add(r)
		}
	}
	if !w.Since.After(before.AddDate(0, 0, 1)) {
		w.Before = &old
	}
	w.Projects = top(projects, func(t Tally) float64 { return t.Took }, 0)
	w.Builds = top(builds, func(t Tally) float64 { return t.Took }, 0)
	w.Failing = top(builds, func(t Tally) float64 { return float64(t.Failed) }, 0)
	w.Tests = top(tests, func(t Tally) float64 { return float64(t.Failed) }, 1)
	return w
}

// top lists the largest ones above least.
func top(m map[string]*Tally, size func(Tally) float64, least float64) []Tally {
	list := []Tally{}
	for _, t := range m {
		if size(*t) > least {
			list = append(list, *t)
		}
	}
	slices.SortFunc(list, func(a, b Tally) int {
		return cmp.Or(cmp.Compare(size(b), size(a)), cmp.Compare(b.Took, a.Took), cmp.Compare(a.Project, b.Project), cmp.Compare(a.What, b.What))
	})
	return list[:min(len(list), weekMost)]
}
