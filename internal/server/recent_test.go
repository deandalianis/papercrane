package server

import (
	"testing"
	"time"

	"github.com/deandalianis/papercrane/internal/config"
	"github.com/deandalianis/papercrane/internal/sched"
)

var noon = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

// fill adds a reading every second and returns the time of the last one.
func fill(r *recent, from time.Time, seconds int, cores float64) time.Time {
	for i := 1; i <= seconds; i++ {
		r.add(from.Add(time.Duration(i)*time.Second), cores)
	}
	return from.Add(time.Duration(seconds) * time.Second)
}

func TestRecentPeak(t *testing.T) {
	r := recent{at: noon}
	near := func(what string, want float64) {
		t.Helper()
		if got := r.peak(); got < want-0.1 || got > want+0.1 {
			t.Errorf("%s: got %.2f, want about %g", what, got, want)
		}
	}
	now := fill(&r, noon, 60, 1)
	near("steady use", 1)
	r.add(now.Add(time.Second), 6)
	now = fill(&r, now.Add(time.Second), 1, 1)
	if got := r.peak(); got > 2.1 {
		t.Errorf("one busy second counted as %.2f cores", got)
	}
	now = fill(&r, now, 25, 8)
	near("busy again", 8)
	now = fill(&r, now, 55, 1)
	near("a pause within the last minute", 8)
	fill(&r, now, 40, 1)
	near("quiet for over a minute", 1)
}

func TestLowUseMeansNothingWhileBuildsAreHeldDown(t *testing.T) {
	for _, c := range []struct {
		name               string
		used, budget, busy float64
		focus, want        bool
	}{
		{"room left", 6, 12, 0.5, false, false},
		{"builds use the whole budget", 11, 12, 0.5, false, true},
		{"other programs use the whole PC", 2, 12, 0.97, false, true},
		{"builds step aside", 1, 12, 0.1, true, true},
	} {
		if got := heldDown(c.used, c.budget, c.busy, c.focus); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestUsualTime(t *testing.T) {
	ran := func(command, rule, state string, minutes ...float64) []*Job {
		var list []*Job
		for _, m := range minutes {
			list = append(list, &Job{Main: `D:\a`, Command: command, Rule: rule, State: state, PeakGB: 1, Started: noon, Ended: noon.Add(time.Duration(m * float64(time.Minute)))})
		}
		return list
	}
	slowed := ran("x", "gradle", Passed, 9)
	slowed[0].Slowed = true
	for _, c := range []struct {
		name    string
		past    []*Job
		rule    string
		elapsed float64
		want    float64 // minutes, 0 if unknown
	}{
		{"nothing known", nil, "gradle", 0, 0},
		{"the same command ran once", ran("x", "gradle", Passed, 4), "gradle", 0, 4},
		{"the middle of its runs", ran("x", "gradle", Passed, 2, 30, 4), "gradle", 0, 4},
		{"the same command beats the same tool", append(ran("x", "gradle", Passed, 4), ran("y", "gradle", Passed, 9, 9, 9)...), "gradle", 0, 4},
		{"the same tool, three runs", ran("y", "gradle", Passed, 2, 3, 9), "gradle", 0, 3},
		{"the same tool, too few runs", ran("y", "gradle", Passed, 2, 3), "gradle", 0, 0},
		{"another tool", ran("y", "dotnet", Passed, 2, 3, 9), "gradle", 0, 0},
		{"commands queued by hand have nothing in common", ran("y", "manual", Passed, 2, 3, 9), "manual", 0, 0},
		{"failed runs take time too", ran("x", "gradle", Failed, 4), "gradle", 0, 4},
		{"cancelled runs say nothing", ran("x", "gradle", Cancelled, 4), "gradle", 0, 0},
		{"slowed runs say nothing", slowed, "gradle", 0, 0},
		{"only longer runs tell about one that runs for a while", ran("x", "gradle", Passed, 1, 2, 2, 8), "gradle", 3, 8},
		{"it already took longer than ever", ran("x", "gradle", Passed, 1, 2), "gradle", 3, 0},
	} {
		j := &Job{Main: `D:\a`, Command: "x", Rule: c.rule}
		got, ok := usualTime(c.past, j, time.Duration(c.elapsed*float64(time.Minute)))
		if want := time.Duration(c.want * float64(time.Minute)); got != want || ok != (want > 0) {
			t.Errorf("%s: got %v %v, want %v", c.name, got, ok, want)
		}
	}
}

// full is a server with one running job that takes the whole budget, two that
// wait for it and one on hold. The running job has gone on for a minute of its usual three.
func full() *Server {
	now := time.Now()
	s := &Server{jobs: map[int]*Job{}, last: map[string]time.Time{}, budget: config.Budget{Amount: config.Amount{CPU: 4, RAMGB: 8}}}
	s.sys.FreeRAM = 64 << 30
	for i, name := range []string{"a", "b", "c", "d"} {
		s.jobs[i+1] = &Job{ID: i + 1, State: Queued, Command: name, Main: name, Dir: name, Rule: "go", CPU: 4, RAMGB: 1, Queued: now}
		s.history = append(s.history, &Job{State: Passed, Command: name, Main: name, Rule: "go", PeakGB: 1, Started: now, Ended: now.Add(3 * time.Minute)})
	}
	r := s.jobs[1]
	r.State, r.Started, r.recent = Running, now.Add(-time.Minute), recent{at: now}
	r.recent.raise(4)
	s.jobs[2].Held = true
	s.jobs[4].Priority = 1
	s.schedule()
	return s
}

func TestStateHasPlacesAndEstimates(t *testing.T) {
	a := full().State().Active
	near := func(got, want int) bool { return got >= want-2 && got <= want+2 }
	if a[0].Place != 0 || a[1].Place != 0 || a[2].Place != 2 || a[3].Place != 1 {
		t.Errorf("places: %d %d %d %d", a[0].Place, a[1].Place, a[2].Place, a[3].Place)
	}
	if a[0].StartsIn != 0 || a[1].StartsIn != 0 || !near(a[2].StartsIn, 300) || !near(a[3].StartsIn, 120) {
		t.Errorf("estimates: %d %d %d %d", a[0].StartsIn, a[1].StartsIn, a[2].StartsIn, a[3].StartsIn)
	}
}

func TestNoEstimatesWhileBuildsAreSlowed(t *testing.T) {
	s := full()
	s.budget.Focus = true
	for _, j := range s.State().Active {
		if j.StartsIn != 0 {
			t.Errorf("job %d starts in %d", j.ID, j.StartsIn)
		}
	}
}

func TestUnusedCoresLetTheNextJobFit(t *testing.T) {
	s := full()
	s.jobs[1].recent = recent{at: time.Now()}
	s.jobs[1].recent.raise(1)
	s.jobs[4].CPU = 2
	s.cfg.Paused = true // look at the numbers without starting a process
	next := func() int {
		lim, running, queued := s.view()
		lim.Paused = ""
		id, _ := sched.Next(time.Now(), lim, running, queued, nil)
		return id
	}
	if got := next(); got != 4 {
		t.Errorf("got %d, want job 4 in the cores that job 1 leaves alone", got)
	}
	s.jobs[1].recent.raise(3)
	if got := next(); got != 0 {
		t.Errorf("job %d started while job 1 was busy", got)
	}
}

func TestHeldDownBuildsKeepTheirReservation(t *testing.T) {
	s := full()
	j := s.jobs[1]
	j.recent = recent{at: noon}
	for i := 1; i <= 90; i++ {
		j.NowCPU = 1
		s.note(noon.Add(time.Duration(i) * time.Second))
	}
	if got := j.recent.peak(); got > 1.1 {
		t.Fatalf("with room left it counts for %.1f", got)
	}
	s.busy = 1
	s.note(noon.Add(91 * time.Second))
	s.busy = 0.5
	s.note(noon.Add(92 * time.Second))
	if got := j.recent.peak(); got > 1.1 {
		t.Fatalf("after one busy second of the PC it counts for %.1f", got)
	}
	s.busy = 1
	for i := 93; i <= 120; i++ {
		s.note(noon.Add(time.Duration(i) * time.Second))
	}
	s.busy = 0
	s.note(noon.Add(121 * time.Second))
	if got := j.recent.peak(); got != 4 {
		t.Fatalf("held down it counts for %.1f", got)
	}
}

func TestAfterAGapAJobCountsInFull(t *testing.T) {
	// The PC slept, or the service was stuck: nobody saw what the job did.
	s := full()
	j := s.jobs[1]
	j.recent = recent{at: noon}
	s.note(noon.Add(time.Hour))
	if got := j.recent.peak(); got != 4 {
		t.Fatalf("it counts for %.1f", got)
	}
}

func TestHeldDownRunsDontTeachSmallerNumbers(t *testing.T) {
	t.Setenv("PAPERCRANE_HOME", t.TempDir())
	for _, c := range []struct {
		name string
		busy int // seconds of the last hundred in which the PC was full
		used float64
		want float64
	}{
		{"with room left", 0, 2, 2},
		{"held down for a moment", 5, 2, 2},
		{"held down for long", 50, 2, 4},
		{"held down, but it still took more", 50, 5, 5},
	} {
		s := full()
		s.learned = map[string][]cost{}
		j, begin := s.jobs[1], time.Now().Add(-100*time.Second)
		j.Started, j.recent = begin, recent{at: begin}
		j.PeakGB, j.AvgCPU = 1, c.used
		for i := 1; i <= 100; i++ {
			s.busy = 0
			if i <= c.busy {
				s.busy = 1
			}
			s.note(begin.Add(time.Duration(i) * time.Second))
		}
		s.finish(j, 0, "")
		if got := s.learned[learnKey("a", "go", "a")]; len(got) != 1 || got[0].CPU != c.want {
			t.Errorf("%s: learned %v, want %g cores", c.name, got, c.want)
		}
	}
}

func TestALostJobHasNoPlace(t *testing.T) {
	t.Setenv("PAPERCRANE_HOME", t.TempDir())
	if err := config.WriteJSON(config.Path("active.json"), []*Job{{ID: 7, State: Queued, Place: 2, Why: "x"}}); err != nil {
		t.Fatal(err)
	}
	s := &Server{}
	s.loadHistory()
	if len(s.history) != 1 || s.history[0].Place != 0 || s.history[0].Why != "" {
		t.Fatalf("got %+v", s.history)
	}
}

func TestTimeLeft(t *testing.T) {
	s := full() // the running job has gone on for one of its usual three minutes
	if got := s.State().Active[0].EndsIn; got < 118 || got > 122 {
		t.Errorf("got %d s", got)
	}
	if got := s.State().Active[1].EndsIn; got != 0 {
		t.Errorf("a waiting job ends in %d s", got)
	}
	s.jobs[1].Started = time.Now().Add(-time.Hour) // longer than ever
	if got := s.State().Active[0].EndsIn; got != 0 {
		t.Errorf("nobody can tell, but got %d s", got)
	}
}
