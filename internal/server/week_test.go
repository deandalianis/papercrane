package server

import (
	"testing"
	"time"

	"github.com/deandalianis/papercrane/internal/config"
)

func TestBrief(t *testing.T) {
	for in, want := range map[string]string{
		"gradlew --continue :app:test --tests '*CartTest' --tests '*A…": "gradlew :app:test",
		"go vet ./..., go test -count=1 ./...":                          "go vet ./..., go test ./...",
		"tsc --noEmit -p .":                                             "tsc .",
		`C:\Py\python.exe S:/tmp/x/seeds.py :a:b src/i18n`:              "python.exe seeds.py :a:b src/i18n",
		"npm ci":                     "npm ci",
		"vitest run a, vitest run a": "vitest run a",
		`"only quoted"`:              `"only quoted"`,
	} {
		if got := brief(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestWeek(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)
	day := func(n int) time.Time { return now.AddDate(0, 0, -n) }
	list := []ran{
		{At: day(14), Main: "a", Project: "a", What: "x", State: Passed, Took: 999},
		{At: day(8), Main: "a", Project: "a", What: "x", State: Failed, Took: 50},
		{At: day(6), Main: "a", Project: "a", What: "x", State: Failed, Took: 10, Waited: 5, Tests: []string{"T"}},
		{At: day(1), Main: "A", Project: "a", What: "x", State: Failed, Took: 30, Tests: []string{"T", "U"}},
		{At: day(0), Main: "b", Project: "b", What: "x", State: Passed, Took: 100},
		{At: day(0), State: reused, Took: 7},
	}
	w := summary(list, now)
	if w.Total.Jobs != 3 || w.Total.Failed != 2 || w.Total.Took != 140 || w.Total.Waited != 5 || w.Reused.Jobs != 1 || w.Reused.Took != 7 {
		t.Fatalf("got %+v", w)
	}
	if w.Before == nil || w.Before.Jobs != 1 || w.Before.Took != 50 {
		t.Fatalf("got %+v", w.Before)
	}
	if len(w.Days) != 7 || w.Days[0].Took != 10 || w.Days[5].Took != 30 || w.Days[6].Took != 100 {
		t.Fatalf("got %+v", w.Days)
	}
	if len(w.Projects) != 2 || w.Projects[0].Project != "b" || w.Projects[1].Jobs != 2 {
		t.Fatalf("got %+v", w.Projects)
	}
	if len(w.Builds) != 2 || w.Builds[1].Longest != 30 || len(w.Failing) != 1 || w.Failing[0].Failed != 2 {
		t.Fatalf("got %+v\n%+v", w.Builds, w.Failing)
	}
	if len(w.Tests) != 1 || w.Tests[0].What != "T" {
		t.Fatalf("got %+v", w.Tests)
	}
	if w := summary([]ran{{At: day(30), State: began}, list[4]}, now); !w.Since.Equal(day(30)) || w.Before == nil || w.Total.Jobs != 1 {
		t.Fatalf("it forgot when the record began: %+v", w)
	}
	if w := summary(list[2:], now); w.Before != nil || !w.Since.Equal(day(6)) {
		t.Fatalf("it compares with days nobody knows: %+v", w)
	}
}

func TestWeekIsKept(t *testing.T) {
	t.Setenv("PAPERCRANE_HOME", t.TempDir())
	now := time.Now()
	job := func(id int, ago time.Duration, state string) *Job {
		return &Job{ID: id, Command: "make", Main: "m", Project: "m", State: state, Queued: now.Add(-ago - 2*time.Minute), Started: now.Add(-ago - time.Minute), Ended: now.Add(-ago)}
	}
	s := &Server{cfg: config.Default(16), history: []*Job{job(1, time.Hour, Passed), {ID: 2, State: Cancelled, Ended: now}}}
	s.loadWeek() // starts with the history
	s.record(job(3, 0, Passed))
	s.record(&Job{ID: 4, State: Cancelled, Ended: now}) // never started
	hidden := job(5, 0, Passed)
	hidden.Hidden = 1
	s.record(hidden)
	lost := job(6, 0, Lost) // perhaps the PC was off for days
	s.record(lost)
	s.remember(ran{At: now.Add(-20 * 24 * time.Hour), State: Passed})
	again := &Server{}
	again.loadWeek()
	if len(again.week) != 4 || again.week[0].State != began || again.week[3].State != Failed || again.week[1].Took != 60 || again.week[1].Waited != 60 {
		t.Fatalf("got %+v", again.week)
	}
}

func TestOldWaitingJobsAreNotStarted(t *testing.T) {
	t.Setenv("PAPERCRANE_HOME", t.TempDir())
	for _, c := range []struct {
		age    time.Duration
		active int
	}{{time.Minute, 1}, {time.Hour, 0}} {
		now := time.Now()
		config.WriteJSON(config.Path("waiting.json"), kept{At: now.Add(-c.age), Jobs: []keptJob{{&Job{ID: 7, Command: "make", State: Queued, Queued: now}, Submit{Command: "make", Env: []string{"A=b"}}}, {&Job{ID: 9, State: Queued}, Submit{}}}})
		s := &Server{cfg: config.Default(16), jobs: map[int]*Job{}, nextID: 1}
		s.takeBack(map[int]bool{9: true})
		if len(s.jobs) != c.active || len(s.history) != 1-c.active || s.nextID != 10 {
			t.Fatalf("after %v: %d active, %+v", c.age, len(s.jobs), s.history)
		}
		if j := s.jobs[7]; j != nil && (len(j.req.Env) != 1 || j.lastSeen.IsZero()) {
			t.Fatalf("got %+v", j)
		}
	}
}
