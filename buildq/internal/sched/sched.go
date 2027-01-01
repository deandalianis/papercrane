// Package sched picks which waiting job starts next. It has no side effects.
package sched

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"time"
)

// Job is the scheduler's view of a job.
type Job struct {
	ID       int
	Project  string
	Dir      string
	Rule     string
	CPU      float64
	RAM      float64
	UsedRAM  float64 // current use, for running jobs
	UsedCPU  float64 // recent peak use, for running jobs
	Priority int
	Held     bool
	Quiet    bool // measures performance, so nothing may run next to it
	Docker   bool // runs in Docker's virtual machine, out of reach of the CPU cap
	Queued   time.Time
	Started  time.Time
}

// Limits is the budget plus what the machine has free right now.
type Limits struct {
	CPU, RAM   float64
	MinFree    float64
	FreeRAM    float64
	HardRAM    bool // builds over the RAM budget fail, so count all they reserved
	MaxJobs    int
	Paused     string        // why nothing may start, or empty
	Quiet      string        // why quiet runs may not start unless bumped, or empty
	Settled    bool          // nothing has run for a few seconds
	NoDocker   string        // why Docker jobs may not start, or empty
	RAMWait    time.Duration // after this long, start one job even if RAM is low
	StarveWait time.Duration // after this long, only bumped jobs may overtake
}

const (
	// Settle is how long a job keeps all the cores it reserved, used or not.
	Settle = time.Minute
	// margin is added to the cores a job was seen to use.
	margin = 0.5
	// together is how much of the RAM that running jobs reserved but don't use
	// counts. They rarely all need the most at the same moment.
	together = 0.8
)

// counted is how many cores a running job takes from the budget. It is never
// more than it reserved: a job that takes more only slows itself and the others,
// because the CPU cap holds for all of them together.
func (j Job) counted(now time.Time) float64 {
	if j.Docker || now.Sub(j.Started) < Settle {
		return j.CPU
	}
	return min(j.CPU, j.UsedCPU+margin)
}

// growth is how much more RAM the running jobs may still take together: what
// counts towards the budget, and towards the RAM that must stay free. The largest
// single job always counts in full. The second number is higher if needed to keep
// three quarters of the free RAM even when all jobs need the most at once.
func growth(l Limits, running []Job) (budget, free float64) {
	most, sum := 0.0, 0.0
	for _, r := range running {
		u := max(0, r.RAM-r.UsedRAM)
		most, sum = max(most, u), sum+u
	}
	if l.HardRAM {
		return sum, sum
	}
	budget = max(most, together*sum)
	return budget, max(budget, sum-l.MinFree/4)
}

func (l Limits) long(now time.Time, j Job) bool { return now.Sub(j.Queued) > l.StarveWait }

// turn is where a quiet run stands among jobs of the same priority: ahead of
// them once it may start, and behind them before that.
func (j Job) turn(l Limits) int {
	switch {
	case !j.Quiet:
		return 0
	case l.Quiet != "" && j.Priority == 0:
		return 1
	}
	return -1
}

// Order returns the waiting jobs in the order in which Next considers them:
// bumped jobs, then long waits, then turns between projects.
func Order(now time.Time, lim Limits, running, queued []Job, last map[string]time.Time) []Job {
	// Turns go by reserved cores. Real use changes every second, and the order
	// would change with it.
	share := map[string]float64{}
	for _, r := range running {
		share[r.Project] += r.CPU
	}
	q := slices.Clone(queued)
	slices.SortStableFunc(q, func(a, b Job) int {
		if c := cmp.Compare(b.Priority, a.Priority); c != 0 {
			return c
		}
		if c := cmp.Compare(a.turn(lim), b.turn(lim)); c != 0 {
			return c
		}
		la, lb := lim.long(now, a), lim.long(now, b)
		switch {
		case la && lb:
			return cmp.Or(a.Queued.Compare(b.Queued), cmp.Compare(a.ID, b.ID))
		case la:
			return -1
		case lb:
			return 1
		}
		return cmp.Or(cmp.Compare(share[a.Project], share[b.Project]),
			last[a.Project].Compare(last[b.Project]), cmp.Compare(a.ID, b.ID))
	})
	return q
}

// Next returns the ID of the job to start, or 0, and why each other job waits.
// last holds when each project last started a job.
func Next(now time.Time, lim Limits, running, queued []Job, last map[string]time.Time) (int, map[int]string) {
	id, why, queued, done := alone(now, lim, running, queued)
	if done {
		return id, why
	}
	more, unused := growth(lim, running)
	cpu, ram := 0.0, more
	folder := map[string]int{}
	for _, r := range running {
		cpu += r.counted(now)
		ram += r.UsedRAM
		folder[r.Dir+"\x00"+r.Rule] = r.ID
	}
	var blocker *Job
	var blocked []int
	var longest time.Time // when the longest wait that could run began
	for _, j := range Order(now, lim, running, queued, last) {
		if j.Held {
			why[j.ID] = "on hold"
			continue
		}
		if lim.Paused != "" {
			why[j.ID] = lim.Paused
			continue
		}
		if lim.NoDocker != "" && j.Docker {
			why[j.ID] = lim.NoDocker
			continue
		}
		if id, busy := folder[j.Dir+"\x00"+j.Rule]; busy {
			why[j.ID] = fmt.Sprintf("job %d is using the same folder", id)
			continue
		}
		if blocker != nil {
			blocked = append(blocked, j.ID)
			if j.Queued.Before(longest) {
				longest = j.Queued
			}
			continue
		}
		reason := ""
		// A job larger than the whole budget may still run, but only alone.
		needCPU, needRAM := min(j.CPU, lim.CPU), min(j.RAM, lim.RAM)
		const eps = 1e-6
		switch {
		case lim.MaxJobs > 0 && len(running) >= lim.MaxJobs:
			reason = fmt.Sprintf("already running %d jobs", len(running))
		case len(running) > 0 && cpu+needCPU > lim.CPU+eps:
			reason = fmt.Sprintf("needs %s CPU cores, %s left in the budget", num(needCPU), num(max(0, lim.CPU-cpu)))
		case len(running) > 0 && ram+needRAM > lim.RAM+eps:
			reason = fmt.Sprintf("needs %s GB RAM, %s left in the budget", num(needRAM), num(max(0, lim.RAM-ram)))
		case lim.FreeRAM-unused-needRAM < lim.MinFree && !(len(running) == 0 && now.Sub(j.Queued) > lim.RAMWait):
			reason = fmt.Sprintf("PC is low on RAM: %s GB free, %s must stay free", num(lim.FreeRAM), num(lim.MinFree))
			if unused >= 0.5 {
				reason += fmt.Sprintf(" and running jobs may still take %s", num(unused))
			}
		}
		if reason == "" {
			return j.ID, why
		}
		why[j.ID] = reason
		if lim.long(now, j) {
			blocker, longest = &j, j.Queued
		}
	}
	for _, id := range blocked {
		if longest.Before(blocker.Queued) { // so it is ahead for another reason
			why[id] = fmt.Sprintf("job %d was bumped and goes first", blocker.ID)
		} else {
			why[id] = fmt.Sprintf("job %d has waited longest and goes first", blocker.ID)
		}
	}
	return 0, why
}

// Starts estimates how long each waiting job still waits, by playing the rules
// forward. takes holds how long each job runs from start to end. A job missing
// from it counts as one that never ends, so the result leaves out every job that
// can't start before it does.
func Starts(now time.Time, lim Limits, running, queued []Job, last map[string]time.Time, takes map[int]time.Duration) map[int]time.Duration {
	running, queued = slices.Clone(running), slices.Clone(queued)
	lim.Settled = true // that only takes seconds
	lim.HardRAM = true // running jobs still grow, which this can't follow
	if last = maps.Clone(last); last == nil {
		last = map[string]time.Time{}
	}
	for i, j := range running {
		if now.Sub(j.Started) < Settle { // too early to tell what it will use
			running[i].UsedCPU = j.CPU
		}
	}
	out := map[int]time.Duration{}
	for t := now; ; {
		for {
			id, _ := Next(t, lim, running, queued, last)
			if id == 0 {
				break
			}
			i := slices.IndexFunc(queued, func(j Job) bool { return j.ID == id })
			j := queued[i]
			queued = slices.Delete(queued, i, i+1)
			out[id] = t.Sub(now)
			j.Started, j.UsedCPU = t, j.CPU
			last[j.Project] = t
			running = append(running, j)
		}
		// Go on to the next moment at which the rules may answer differently.
		var next time.Time
		at := func(m time.Time) {
			if m.After(t) && (next.IsZero() || m.Before(next)) {
				next = m
			}
		}
		for _, j := range running {
			if d, ok := takes[j.ID]; ok {
				at(j.Started.Add(d))
			}
		}
		for _, j := range queued {
			at(j.Queued.Add(lim.StarveWait + 1))
			at(j.Queued.Add(lim.RAMWait + 1))
		}
		if next.IsZero() || len(queued) == 0 {
			return out
		}
		t = next
		running = slices.DeleteFunc(running, func(j Job) bool {
			d, ok := takes[j.ID]
			if !ok || j.Started.Add(d).After(t) {
				return false
			}
			lim.FreeRAM += j.UsedRAM
			return true
		})
	}
}

func num(f float64) string {
	s := fmt.Sprintf("%.1f", f)
	if s[len(s)-2:] == ".0" {
		return s[:len(s)-2]
	}
	return s
}
