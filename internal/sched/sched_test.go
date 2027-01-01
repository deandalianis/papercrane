package sched

import (
	"maps"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func lim() Limits {
	return Limits{CPU: 8, RAM: 16, MinFree: 4, FreeRAM: 40, RAMWait: 10 * time.Minute, StarveWait: 5 * time.Minute}
}

// job is waiting since t0 or, as a running job, busy on all its cores since t0.
func job(id int, project string, cpu, ram float64) Job {
	return Job{ID: id, Project: project, Dir: project, Rule: "r" + string(rune('a'+id)), CPU: cpu, RAM: ram, UsedCPU: cpu, Queued: t0, Started: t0}
}

func TestStaysInBudget(t *testing.T) {
	run := []Job{job(1, "a", 6, 4)}
	id, why := Next(t0, lim(), run, []Job{job(2, "b", 4, 4)}, nil)
	if id != 0 || !strings.Contains(why[2], "CPU") {
		t.Fatalf("got %d %v", id, why)
	}
	run[0].CPU, run[0].UsedRAM = 2, 14 // it uses more than it asked for
	id, why = Next(t0, lim(), run, []Job{job(2, "b", 4, 4)}, nil)
	if id != 0 || !strings.Contains(why[2], "RAM") {
		t.Fatalf("got %d %v", id, why)
	}
}

func TestOversizedJobRunsAlone(t *testing.T) {
	big := job(2, "b", 32, 64)
	if id, _ := Next(t0, lim(), nil, []Job{big}, nil); id != 2 {
		t.Fatal("an oversized job must run when nothing else does")
	}
	if id, _ := Next(t0, lim(), []Job{job(1, "a", 1, 1)}, []Job{big}, nil); id != 0 {
		t.Fatal("an oversized job must not run next to others")
	}
}

func TestLowRAMWaitsThenGivesIn(t *testing.T) {
	l := lim()
	l.FreeRAM = 5
	q := []Job{job(1, "a", 2, 4)}
	if id, why := Next(t0, l, nil, q, nil); id != 0 || !strings.Contains(why[1], "low on RAM") {
		t.Fatalf("got %d %v", id, why)
	}
	if id, _ := Next(t0.Add(11*time.Minute), l, nil, q, nil); id != 1 {
		t.Fatal("it must not wait forever")
	}
	// RAM that running jobs reserved but have not used yet is not free.
	l.FreeRAM = 14
	run := []Job{job(2, "b", 2, 8)}
	if id, _ := Next(t0, l, run, q, nil); id != 0 {
		t.Fatal("reserved RAM was counted as free")
	}
}

func TestProjectsTakeTurns(t *testing.T) {
	last := map[string]time.Time{"a": t0}
	q := []Job{job(1, "a", 2, 1), job(2, "a", 2, 1), job(3, "b", 2, 1)}
	if id, _ := Next(t0, lim(), nil, q, last); id != 3 {
		t.Fatalf("got %d, want the project that has not run", id)
	}
	q[1].Priority = 1
	if id, _ := Next(t0, lim(), nil, q, last); id != 2 {
		t.Fatalf("got %d, want the bumped job", id)
	}
}

func TestSmallJobsOvertakeOnlyForAWhile(t *testing.T) {
	run := []Job{job(1, "a", 6, 2)}
	q := []Job{job(2, "b", 6, 2), job(3, "c", 1, 1)}
	if id, _ := Next(t0, lim(), run, q, nil); id != 3 {
		t.Fatalf("got %d, want the small job", id)
	}
	if id, why := Next(t0.Add(6*time.Minute), lim(), run, q, nil); id != 0 || !strings.Contains(why[3], "job 2") {
		t.Fatalf("got %d %v, want job 2 protected", id, why)
	}
}

func TestSameFolderHoldAndPause(t *testing.T) {
	a, b := job(1, "a", 1, 1), job(2, "a", 1, 1)
	b.Rule = a.Rule
	if id, _ := Next(t0, lim(), []Job{a}, []Job{b}, nil); id != 0 {
		t.Fatal("the same tool must not run twice in one folder")
	}
	b.Rule, b.Held = "other", true
	if id, _ := Next(t0, lim(), nil, []Job{b}, nil); id != 0 {
		t.Fatal("a held job started")
	}
	b.Held = false
	l := lim()
	l.Paused = "paused"
	if id, _ := Next(t0, l, nil, []Job{b}, nil); id != 0 {
		t.Fatal("a job started while paused")
	}
	l.Paused, l.NoDocker, b.Docker = "", "no docker", true
	if id, why := Next(t0, l, nil, []Job{b, job(3, "c", 1, 1)}, nil); id != 3 || why[2] != "no docker" {
		t.Fatalf("got %d %v", id, why)
	}
}

func TestCountsRealCPUUseAfterAMinute(t *testing.T) {
	for _, c := range []struct {
		name   string
		ran    time.Duration
		used   float64
		docker bool
		starts bool
	}{
		{"a job that just started may still get busy", 59 * time.Second, 1, false, false},
		{"cores it leaves alone are free after a minute", time.Minute, 1, false, true},
		{"there is a margin above its peak", time.Minute, 1.6, false, false},
		{"a job that gets busy again gets its cores back", 10 * time.Minute, 6, false, false},
		{"Docker is out of reach of the CPU cap", 10 * time.Minute, 1, true, false},
	} {
		r := job(1, "a", 6, 1)
		r.Started, r.UsedCPU, r.Docker = t0.Add(-c.ran), c.used, c.docker
		id, why := Next(t0, lim(), []Job{r}, []Job{job(2, "b", 6, 1)}, nil)
		if (id == 2) != c.starts {
			t.Errorf("%s: got %d %v", c.name, id, why)
		}
	}
}

func TestAJobNeverCountsForMoreThanItReserved(t *testing.T) {
	r := job(1, "a", 2, 1)
	r.Started, r.UsedCPU = t0.Add(-time.Hour), 8
	if id, why := Next(t0, lim(), []Job{r}, []Job{job(2, "b", 6, 1)}, nil); id != 2 {
		t.Fatalf("one greedy job stopped the queue: %v", why)
	}
}

func TestRAMRulesIgnoreCPUUse(t *testing.T) {
	r := job(1, "a", 6, 14)
	r.Started, r.UsedCPU, r.UsedRAM = t0.Add(-time.Hour), 0, 1
	if id, why := Next(t0, lim(), []Job{r}, []Job{job(2, "b", 1, 4)}, nil); id != 0 || !strings.Contains(why[2], "RAM") {
		t.Fatalf("got %d %v", id, why)
	}
}

// late is a job that waited for some minutes at t0.
func late(id int, project string, cpu float64, minutes int) Job {
	j := job(id, project, cpu, 1)
	j.Queued = t0.Add(-time.Duration(minutes) * time.Minute)
	return j
}

func TestOnlyBumpedJobsPassTheLongestWait(t *testing.T) {
	// Project a uses the most cores, so b and c are sorted ahead of it.
	run := []Job{job(1, "a", 6, 1)}
	old, small := late(2, "a", 6, 29), late(3, "b", 1, 0)
	id, why := Next(t0, lim(), run, []Job{old, small}, nil)
	if id != 0 || why[3] != "job 2 has waited longest and goes first" {
		t.Fatalf("got %d %v, want job 2 protected", id, why)
	}
	small.Priority = 1
	if id, _ = Next(t0, lim(), run, []Job{old, small}, nil); id != 3 {
		t.Fatalf("got %d, want the bumped job", id)
	}
	// With room for it, it also goes before newer jobs of other projects.
	small.Priority = 0
	if id, _ = Next(t0, lim(), []Job{job(1, "a", 1, 1)}, []Job{small, old}, nil); id != 2 {
		t.Fatalf("got %d, want the longest wait", id)
	}
}

func TestTheReasonNamesTheLongestWait(t *testing.T) {
	run := []Job{job(1, "a", 7, 1)}
	q := []Job{late(70, "a", 6, 29), late(84, "b", 6, 20), late(90, "c", 1, 1)}
	_, why := Next(t0, lim(), run, q, nil)
	for _, id := range []int{84, 90} {
		if why[id] != "job 70 has waited longest and goes first" {
			t.Errorf("job %d: %s", id, why[id])
		}
	}
	// A bumped job that waited long goes first too, but not for its wait.
	q[1].Priority = 1
	_, why = Next(t0, lim(), run, q, nil)
	for _, id := range []int{70, 90} {
		if why[id] != "job 84 was bumped and goes first" {
			t.Errorf("job %d: %s", id, why[id])
		}
	}
}

func TestALongWaitThatCannotRunBlocksNobody(t *testing.T) {
	for name, change := range map[string]func(*Job, *Limits){
		"on hold":          func(j *Job, _ *Limits) { j.Held = true },
		"busy folder":      func(j *Job, _ *Limits) { j.Dir, j.Rule = "a", "x" },
		"Docker held back": func(j *Job, l *Limits) { j.Docker, l.NoDocker = true, "no docker" },
	} {
		run := job(1, "a", 1, 1)
		run.Rule = "x"
		l, old := lim(), late(2, "b", 8, 29)
		change(&old, &l)
		if id, why := Next(t0, l, []Job{run}, []Job{old, late(3, "c", 1, 1)}, nil); id != 3 {
			t.Errorf("%s: got %d %v", name, id, why)
		}
		// The next longest wait is then the one to protect.
		q := []Job{old, late(3, "c", 8, 9), late(4, "d", 1, 1)}
		if id, why := Next(t0, l, []Job{run}, q, nil); id != 0 || why[4] != "job 3 has waited longest and goes first" {
			t.Errorf("%s: got %d %v", name, id, why)
		}
	}
}

func ids(list []Job) (out []int) {
	for _, j := range list {
		out = append(out, j.ID)
	}
	return out
}

func TestOrderIsTheOneJobsAreConsideredIn(t *testing.T) {
	bumped := late(7, "a", 1, 0)
	bumped.Priority = 1
	q := []Job{late(2, "a", 1, 2), late(3, "b", 1, 1), late(5, "a", 1, 6), late(4, "b", 1, 9), bumped}
	got := ids(Order(t0, lim(), []Job{job(1, "a", 2, 1)}, q, nil))
	if want := []int{7, 4, 5, 3, 2}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestStartsFollowsTheRules(t *testing.T) {
	m := time.Minute
	run := []Job{job(1, "a", 8, 1)}
	q := []Job{job(2, "b", 8, 1), job(3, "c", 4, 1), job(4, "d", 4, 1), job(5, "e", 8, 1)}
	takes := map[int]time.Duration{1: 3 * m, 2: 4 * m, 3: m, 4: 2 * m, 5: m}
	got := Starts(t0.Add(m), lim(), run, q, nil, takes)
	want := map[int]time.Duration{2: 2 * m, 3: 6 * m, 4: 6 * m, 5: 8 * m}
	if !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestStartsSaysNothingWithoutABasis(t *testing.T) {
	m := time.Minute
	full := []Job{job(1, "a", 8, 1)}
	held := job(2, "b", 1, 1)
	held.Held = true
	paused := lim()
	paused.Paused = "paused"
	for _, c := range []struct {
		name  string
		lim   Limits
		q     []Job
		takes map[int]time.Duration
		want  map[int]time.Duration
	}{
		{"nobody knows when the running job ends", lim(), []Job{job(2, "b", 1, 1)}, nil, nil},
		{"the job before it has no known end", lim(), []Job{job(2, "b", 8, 1), job(3, "c", 8, 1)}, map[int]time.Duration{1: m, 3: m}, map[int]time.Duration{2: m}},
		{"on hold", lim(), []Job{held}, map[int]time.Duration{1: m, 2: m}, nil},
		{"paused", paused, []Job{job(2, "b", 1, 1)}, map[int]time.Duration{1: m, 2: m}, nil},
	} {
		if got := Starts(t0, c.lim, full, c.q, nil, c.takes); !maps.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestStartsExpectsAFreshJobToGetBusy(t *testing.T) {
	r := job(1, "a", 8, 1)
	r.UsedCPU = 0
	now, q := t0.Add(2*time.Second), []Job{job(2, "b", 4, 1)}
	want := map[int]time.Duration{2: 20*time.Minute - 2*time.Second}
	if got := Starts(now, lim(), []Job{r}, q, nil, map[int]time.Duration{1: 20 * time.Minute}); !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := Starts(now, lim(), []Job{r}, q, nil, nil); len(got) != 0 {
		t.Errorf("got %v for a job that nobody knows about", got)
	}
}

func TestStartsLeavesItsInputAlone(t *testing.T) {
	last := map[string]time.Time{"b": t0}
	run, q := []Job{job(1, "a", 8, 1)}, []Job{job(2, "b", 8, 1)}
	Starts(t0, lim(), run, q, last, map[int]time.Duration{1: time.Minute, 2: time.Minute})
	if len(run) != 1 || run[0].ID != 1 || len(q) != 1 || q[0].ID != 2 || !last["b"].Equal(t0) {
		t.Fatalf("changed to %v %v %v", run, q, last)
	}
}

// Random workloads whose use goes up and down: jobs start only into cores and
// RAM that are free by the rules, nobody passes the longest wait, and every job
// finishes.
func TestSimulation(t *testing.T) {
	over := 0
	for seed := int64(0); seed < 200; seed++ {
		r := rand.New(rand.NewSource(seed))
		l, last := lim(), map[string]time.Time{}
		var queued, running []Job
		ends := map[int]time.Time{}
		for i := 1; i <= 40; i++ {
			j := job(i, string(rune('a'+r.Intn(5))), 1+float64(r.Intn(12)), 1+float64(r.Intn(20)))
			j.Rule, j.Docker = string(rune('p'+r.Intn(4))), r.Intn(8) == 0
			j.Queued = t0.Add(time.Duration(i/4) * time.Minute)
			if r.Intn(10) == 0 {
				j.Priority = 1
			}
			queued = append(queued, j)
		}
		now := t0
		for step := 0; len(queued)+len(running) > 0; step++ {
			if step > 5000 {
				t.Fatalf("seed %d: %d jobs never finished", seed, len(queued))
			}
			for {
				var here []Job
				for _, j := range queued {
					if !j.Queued.After(now) {
						here = append(here, j)
					}
				}
				id, _ := Next(now, l, running, here, last)
				if id == 0 {
					break
				}
				var cpu, ram, left, most float64
				busy := map[string]bool{}
				for _, j := range running {
					c := j.CPU
					if !j.Docker && now.Sub(j.Started) >= time.Minute {
						c = min(c, j.UsedCPU+0.5)
					}
					cpu, ram = cpu+c, ram+j.UsedRAM
					left, most = left+max(0, j.RAM-j.UsedRAM), max(most, j.RAM-j.UsedRAM)
					busy[j.Dir+j.Rule] = true
				}
				ram += max(most, 0.8*left)
				i := slices.IndexFunc(queued, func(j Job) bool { return j.ID == id })
				j := queued[i]
				if len(running) > 0 && (cpu+min(j.CPU, l.CPU) > l.CPU+1e-6 || ram+min(j.RAM, l.RAM) > l.RAM+1e-6) {
					t.Fatalf("seed %d: job %d started with cpu %v ram %v taken", seed, id, cpu, ram)
				}
				for _, o := range here {
					if now.Sub(o.Queued) > l.StarveWait && o.Queued.Before(j.Queued) && o.Priority >= j.Priority && !busy[o.Dir+o.Rule] {
						t.Fatalf("seed %d: job %d passed job %d", seed, id, o.ID)
					}
				}
				queued = slices.Delete(queued, i, i+1)
				j.Started = now
				running = append(running, j)
				ends[id], last[j.Project] = now.Add(time.Duration(1+r.Intn(8))*time.Minute), now
			}
			var cpu float64
			for i := range running {
				cpu += running[i].CPU
				running[i].UsedCPU = r.Float64() * running[i].CPU
				running[i].UsedRAM = 1.2 * r.Float64() * running[i].RAM
			}
			if len(running) > 1 && cpu > l.CPU {
				over++
			}
			now = now.Add(time.Minute)
			running = slices.DeleteFunc(running, func(j Job) bool { return !ends[j.ID].After(now) })
		}
	}
	if over == 0 {
		t.Fatal("unused cores never let another job start")
	}
}

func TestRunningJobsRarelyAllNeedTheirRAMAtOnce(t *testing.T) {
	l := lim() // 16 GB, 4 stay free
	ram := func(id int, reserved, used float64) Job {
		j := job(id, "p"+string(rune('a'+id)), 1, reserved)
		j.Started, j.UsedRAM = t0, used
		return j
	}
	three := []Job{ram(1, 4, 0), ram(2, 4, 0), ram(3, 5, 1)}
	for _, c := range []struct {
		name    string
		hard    bool
		free    float64
		running []Job
		need    float64
		starts  bool
	}{
		// 1 in use and 0.8 * 12 to come leave 5.4 of the budget.
		{"four fifths count", false, 40, three, 5, true},
		{"but no less", false, 40, three, 6, false},
		{"all of it with a strict limit", true, 40, three, 5, false},
		{"one job counts in full", false, 40, []Job{ram(1, 10, 0)}, 7, false},
		{"the one with the most left counts in full", false, 40, []Job{ram(1, 10, 0), ram(2, 1, 0)}, 7, false},
		{"more than reserved counts as well", false, 40, []Job{ram(1, 4, 12)}, 5, false},
		// 12 may still come. Three of the 4 GB must survive even that.
		{"the free RAM may count less", false, 20, three, 5, true},
		{"but keeps three quarters", false, 19.9, three, 5, false},
		{"and all of it with a strict limit", true, 20, []Job{ram(1, 4, 0), ram(2, 4, 0), ram(3, 3, 0)}, 5, true},
		{"strict, a little less", true, 19.9, []Job{ram(1, 4, 0), ram(2, 4, 0), ram(3, 3, 0)}, 5, false},
	} {
		l.HardRAM, l.FreeRAM = c.hard, c.free
		id, why := Next(t0, l, c.running, []Job{job(9, "z", 1, c.need)}, nil)
		if (id == 9) != c.starts {
			t.Errorf("%s: started %d, %q", c.name, id, why[9])
		}
	}
}

func TestPausedJobsOnlyTakeRAM(t *testing.T) {
	l := lim()
	still := job(1, "a", l.CPU, 4)
	still.Frozen, still.UsedRAM = true, 4
	next := job(2, "b", l.CPU, 1)
	if id, why := Next(t0, l, []Job{still}, []Job{next}, nil); id != 2 {
		t.Errorf("its cores are free: %v", why)
	}
	// A test that runs alone doesn't wait for it, as that could take hours.
	next.Quiet, l.Settled = true, true
	if id, why := Next(t0, l, []Job{still}, []Job{next}, nil); id != 2 {
		t.Errorf("a quiet run waits: %v", why)
	}
	// Its folder stays taken, and with a hard limit its RAM counts.
	same := job(3, "a", 1, 1)
	same.Dir, same.Rule = still.Dir, still.Rule
	if id, _ := Next(t0, l, []Job{still}, []Job{same}, nil); id != 0 {
		t.Error("two builds in one folder")
	}
	l.HardRAM = true
	if id, _ := Next(t0, l, []Job{still}, []Job{job(4, "b", 1, l.RAM)}, nil); id != 0 {
		t.Error("it would go over the hard limit")
	}
}
