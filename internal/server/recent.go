package server

import (
	"math"
	"runtime"
	"slices"
	"time"

	"github.com/deandalianis/papercrane/internal/config"
	"github.com/deandalianis/papercrane/internal/sched"
)

const (
	recentSmooth = 5 * time.Second  // evens out single busy seconds
	recentWindow = time.Minute      // builds pause between steps, so look back this far
	recentGap    = 10 * time.Second // after this long without a reading, nobody knows
)

// recent keeps the CPU use of a job over the last minute.
type recent struct {
	at     time.Time // of the last reading; the start of the job before that
	smooth float64
	seen   []reading
}

type reading struct {
	at    time.Time
	cores float64
}

func (r *recent) add(now time.Time, cores float64) {
	r.smooth += (cores - r.smooth) * (1 - math.Exp(-float64(now.Sub(r.at))/float64(recentSmooth)))
	r.at = now
	r.seen = slices.DeleteFunc(r.seen, func(o reading) bool { return now.Sub(o.at) > recentWindow })
	r.seen = append(r.seen, reading{now, r.smooth})
}

// raise notes that the job may need this many cores, whatever it uses now.
func (r *recent) raise(cores float64) { r.seen = append(r.seen, reading{r.at, cores}) }

func (r *recent) peak() float64 {
	most := 0.0
	for _, o := range r.seen {
		most = max(most, o.cores)
	}
	return most
}

// heldDown tells whether builds may get less CPU than they ask for, so that low
// use doesn't show low need: they step aside for a program, they fill their
// budget, or the whole PC is busy. used and budget are cores, busy is a share.
func heldDown(used, budget, busy float64, focus bool) bool {
	return focus || used >= 0.9*budget || busy >= 0.95
}

// note adds a reading to every running job. While builds are held down, each
// counts for all it reserved, and for a minute after that.
func (s *Server) note(now time.Time) {
	used, gaps := 0.0, map[int]time.Duration{}
	s.pc.add(now, s.busy)
	for _, j := range s.jobs {
		if j.State == Running && !j.Frozen {
			gap := now.Sub(j.recent.at)
			gaps[j.ID] = gap
			j.recent.add(now, j.NowCPU)
			if gap > recentGap {
				j.recent.raise(j.CPU)
			}
			if !j.Docker { // the cap doesn't reach Docker
				used += j.recent.smooth
			}
		}
	}
	if !heldDown(used, min(s.budget.CPU, float64(runtime.NumCPU())), s.pc.smooth, s.budget.Focus) {
		return
	}
	for _, j := range s.jobs {
		if j.State == Running && !j.Frozen {
			j.recent.raise(j.CPU)
			j.squeezed += gaps[j.ID]
		}
	}
}

// usualTime returns how long a job takes from start to end, going by past runs of
// the same command or else of the same tool in the project. For a job that has run
// for a while, only runs that took longer count. It is false if nothing tells.
func usualTime(history []*Job, j *Job, elapsed time.Duration) (time.Duration, bool) {
	var same, tool []time.Duration
	for i := len(history) - 1; i >= 0; i-- {
		h := history[i]
		if h.Rule != j.Rule || !config.Same(h.Main, j.Main) || h.State != Passed && h.State != Failed || h.PeakGB == 0 || h.Slowed {
			continue
		}
		d := h.ran(h.Ended)
		if len(tool) < usualRuns {
			tool = append(tool, d)
		}
		if len(same) < usualRuns && h.Command == j.Command {
			same = append(same, d)
		}
	}
	past := same
	if len(same) == 0 && len(tool) >= usualLeast && j.Rule != "manual" { // those have nothing in common
		past = tool
	}
	past = slices.DeleteFunc(past, func(d time.Duration) bool { return d <= elapsed })
	if len(past) == 0 {
		return 0, false
	}
	slices.Sort(past)
	return past[len(past)/2], true
}

// endsIn estimates in how many seconds a running job ends, or returns 0 if
// nobody can tell. The lock must be held.
func (s *Server) endsIn(j *Job) int {
	if j.State != Running || j.Frozen || s.budget.Focus {
		return 0
	}
	elapsed := j.ran(time.Now())
	if d, ok := usualTime(s.history, j, elapsed); ok {
		return max(1, int((d-elapsed).Seconds()+0.5))
	}
	return 0
}

// startsIn estimates in how many seconds each waiting job starts. It leaves out
// the jobs for which nobody can tell. The lock must be held.
func (s *Server) startsIn() map[int]int {
	out := map[int]int{}
	if s.budget.Focus {
		return out // builds are slowed, by nobody knows how much
	}
	lim, running, queued := s.view()
	if len(queued) == 0 || lim.Paused != "" || lim.Hold != "" {
		return out
	}
	now := time.Now()
	takes := map[int]time.Duration{}
	for _, j := range s.jobs {
		if j.Frozen {
			continue // nobody knows when it goes on
		}
		elapsed := time.Duration(0)
		if j.State == Running {
			elapsed = j.ran(now)
		}
		if d, ok := usualTime(s.history, j, elapsed); ok {
			takes[j.ID] = d
		}
	}
	for id, d := range sched.Starts(now, lim, running, queued, s.last, takes) {
		out[id] = max(1, int(d.Seconds()+0.5))
	}
	return out
}
