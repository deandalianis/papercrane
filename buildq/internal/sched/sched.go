// Package sched picks which waiting job starts next. It has no side effects.
package sched

import (
	"fmt"
	"sort"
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
	Priority int
	Held     bool
	Quiet    bool // measures performance, so nothing may run next to it
	Docker   bool // runs in Docker's virtual machine, out of reach of the CPU cap
	Queued   time.Time
}

// Limits is the budget plus what the machine has free right now.
type Limits struct {
	CPU, RAM   float64
	MinFree    float64
	FreeRAM    float64
	MaxJobs    int
	Paused     string        // why nothing may start, or empty
	Quiet      string        // why quiet runs may not start unless bumped, or empty
	Settled    bool          // nothing has run for a few seconds
	NoDocker   string        // why Docker jobs may not start, or empty
	RAMWait    time.Duration // after this long, start one job even if RAM is low
	StarveWait time.Duration // after this long, stop letting smaller jobs overtake
}

// Next returns the ID of the job to start, or 0, and why each other job waits.
// last holds when each project last started a job.
func Next(now time.Time, lim Limits, running, queued []Job, last map[string]time.Time) (int, map[int]string) {
	id, why, queued, done := alone(now, lim, running, queued)
	if done {
		return id, why
	}
	var cpu, ram, unused float64
	share := map[string]float64{}
	folder := map[string]int{}
	for _, r := range running {
		cpu += r.CPU
		ram += max(r.RAM, r.UsedRAM)
		unused += max(0, r.RAM-r.UsedRAM)
		share[r.Project] += r.CPU
		folder[r.Dir+"\x00"+r.Rule] = r.ID
	}
	q := append([]Job(nil), queued...)
	sort.SliceStable(q, func(i, j int) bool {
		a, b := q[i], q[j]
		if a.Priority != b.Priority {
			return a.Priority > b.Priority
		}
		if share[a.Project] != share[b.Project] {
			return share[a.Project] < share[b.Project]
		}
		if la, lb := last[a.Project], last[b.Project]; !la.Equal(lb) {
			return la.Before(lb)
		}
		return a.ID < b.ID
	})
	blocker := 0
	for _, j := range q {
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
		if blocker != 0 {
			why[j.ID] = fmt.Sprintf("job %d has waited longest and goes first", blocker)
			continue
		}
		reason := ""
		// A job larger than the whole budget may still run, but only alone.
		needCPU, needRAM := min(j.CPU, lim.CPU), min(j.RAM, lim.RAM)
		waited := now.Sub(j.Queued)
		const eps = 1e-6
		switch {
		case lim.MaxJobs > 0 && len(running) >= lim.MaxJobs:
			reason = fmt.Sprintf("already running %d jobs", len(running))
		case len(running) > 0 && cpu+needCPU > lim.CPU+eps:
			reason = fmt.Sprintf("needs %s CPU cores, %s left in the budget", num(needCPU), num(max(0, lim.CPU-cpu)))
		case len(running) > 0 && ram+needRAM > lim.RAM+eps:
			reason = fmt.Sprintf("needs %s GB RAM, %s left in the budget", num(needRAM), num(max(0, lim.RAM-ram)))
		case lim.FreeRAM-unused-needRAM < lim.MinFree && !(len(running) == 0 && waited > lim.RAMWait):
			reason = fmt.Sprintf("PC is low on RAM, %s GB free", num(lim.FreeRAM))
		}
		if reason == "" {
			return j.ID, why
		}
		why[j.ID] = reason
		if waited > lim.StarveWait {
			blocker = j.ID
		}
	}
	return 0, why
}

func num(f float64) string {
	s := fmt.Sprintf("%.1f", f)
	if s[len(s)-2:] == ".0" {
		return s[:len(s)-2]
	}
	return s
}
