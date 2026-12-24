package sched

import (
	"math/rand"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func lim() Limits {
	return Limits{CPU: 8, RAM: 16, MinFree: 4, FreeRAM: 40, RAMWait: 10 * time.Minute, StarveWait: 5 * time.Minute}
}
func job(id int, project string, cpu, ram float64) Job {
	return Job{ID: id, Project: project, Dir: project, Rule: "r" + string(rune('a'+id)), CPU: cpu, RAM: ram, Queued: t0}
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

// Random workloads: the budget is never exceeded and every job finishes.
func TestSimulation(t *testing.T) {
	for seed := int64(0); seed < 200; seed++ {
		r := rand.New(rand.NewSource(seed))
		l, last := lim(), map[string]time.Time{}
		var queued, running []Job
		ends := map[int]time.Time{}
		for i := 1; i <= 40; i++ {
			j := job(i, string(rune('a'+r.Intn(5))), 1+float64(r.Intn(12)), 1+float64(r.Intn(20)))
			j.Rule = string(rune('p' + r.Intn(4)))
			queued = append(queued, j)
		}
		now := t0
		for step := 0; len(queued)+len(running) > 0; step++ {
			if step > 5000 {
				t.Fatalf("seed %d: %d jobs never finished", seed, len(queued))
			}
			for {
				id, _ := Next(now, l, running, queued, last)
				if id == 0 {
					break
				}
				for i, j := range queued {
					if j.ID == id {
						queued = append(queued[:i:i], queued[i+1:]...)
						running = append(running, j)
						ends[id], last[j.Project] = now.Add(time.Duration(1+r.Intn(8))*time.Minute), now
						break
					}
				}
			}
			var cpu, ram float64
			for _, j := range running {
				cpu, ram = cpu+j.CPU, ram+j.RAM
			}
			if len(running) > 1 && (cpu > l.CPU || ram > l.RAM) {
				t.Fatalf("seed %d: over budget with cpu %v ram %v", seed, cpu, ram)
			}
			now = now.Add(time.Minute)
			keep := running[:0:0]
			for _, j := range running {
				if ends[j.ID].After(now) {
					keep = append(keep, j)
				}
			}
			running = keep
		}
	}
}
