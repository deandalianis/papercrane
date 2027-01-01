package server

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/deandalianis/papercrane/internal/proc"
	"github.com/deandalianis/papercrane/internal/sched"
)

// Quiet runs measure performance, so they run alone, while nobody uses the PC.
const (
	settleTime = 5 * time.Second  // from the end of the last build
	quietTurn  = 30 * time.Minute // then the other jobs get as long
	tooLoud    = 0.15             // of the PC, used by other programs on average
	loudWindow = 10 * time.Second
)

// quiet is what the service keeps about quiet runs.
type quiet struct {
	from, end time.Time // of the current row of them
	rest      time.Time // until then the other jobs have their turn
	calm      time.Time // since when one only waits for the PC to settle
	gpu       int       // percent in use just before, or -1
}

// point is how much the PC and a job had done at one moment.
type point struct {
	at  time.Time
	sys proc.System
	own time.Duration
}

// hearing is what was noticed during a quiet run.
type hearing struct {
	start, mark point
	worst       float64
	gpu         int
	here        bool // somebody used the PC
}

// others is the part of the PC that other programs used between two points.
func others(a, b point) float64 {
	wall := float64(b.at.Sub(a.at)) * float64(runtime.NumCPU())
	if b.sys.Total <= a.sys.Total || wall <= 0 {
		return 0
	}
	busy := float64(b.sys.Busy-a.sys.Busy) / float64(b.sys.Total-a.sys.Total)
	return min(1, max(0, busy-float64(b.own-a.own)/wall))
}

// quietLimits tells the scheduler whether quiet runs may start.
func (s *Server) quietLimits(lim *sched.Limits, now time.Time) {
	lim.Settled = !s.quiet.calm.IsZero() && now.Sub(s.quiet.calm) >= settleTime
	if runtime.GOOS == "windows" && s.cfg.AwayMinutes > 0 && !s.away {
		lim.Quiet = "measures performance, so it waits until you are away. \"Run next\" on the page or `papercrane bump` starts it sooner"
		return
	}
	if now.Before(s.quiet.rest) {
		for _, j := range s.jobs {
			if j.State == Queued && !j.Quiet && !s.held(j) {
				lim.Quiet = "other jobs have their turn until " + s.quiet.rest.Format("15:04")
				return
			}
		}
	}
}

// settle notes when a quiet run is next and nothing else runs any more.
func (s *Server) settle(why map[int]string, now time.Time) {
	for id, w := range why {
		lowRAM := strings.HasPrefix(w, "PC is low on RAM") && s.jobs[id] != nil && s.jobs[id].Quiet
		if w != sched.Settling && !lowRAM {
			continue
		}
		if s.quiet.calm.IsZero() {
			s.quiet.calm, s.quiet.gpu = now, -1
			go func() {
				n := gpuLoad()
				s.mu.Lock()
				s.quiet.gpu = n
				s.mu.Unlock()
			}()
		}
		return
	}
	s.quiet.calm = time.Time{}
}

// gpuLoad is how busy the busiest NVIDIA card is in percent, or -1.
func gpuLoad() int {
	ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	c := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=utilization.gpu", "--format=csv,noheader,nounits")
	proc.Hide(c)
	b, err := c.Output()
	if err != nil {
		return -1
	}
	most := -1
	for _, l := range strings.Split(string(b), "\n") {
		if n, err := strconv.Atoi(strings.TrimSpace(l)); err == nil {
			most = max(most, n)
		}
	}
	return most
}

// quietRuns reports whether a quiet run is going on.
func (s *Server) quietRuns() bool {
	for _, j := range s.jobs {
		if j.Quiet && j.State == Running {
			return true
		}
	}
	return false
}

// quietStart and quietEnd go around a quiet run. The lock must be held.
func (s *Server) quietStart(j *Job, now time.Time) {
	if s.quiet.from.IsZero() || now.Sub(s.quiet.end) > 5*time.Minute {
		s.quiet.from = now
	}
	p := point{at: now, sys: proc.ReadSystem()}
	j.heard = hearing{start: p, mark: p, gpu: s.quiet.gpu, here: !s.away}
	s.setCaps()
}

func (s *Server) quietEnd(j *Job) {
	s.quiet.end = j.Ended
	if !s.quiet.from.IsZero() && j.Ended.Sub(s.quiet.from) >= quietTurn {
		s.quiet.rest, s.quiet.from = j.Ended.Add(quietTurn), time.Time{}
	}
	s.setCaps()
}

// listen notes what else the PC does during a quiet run.
func (s *Server) listen(j *Job, now time.Time, last bool) {
	h := &j.heard
	h.here = h.here || !s.away
	p := point{now, proc.ReadSystem(), j.group.Usage().CPU + j.vmCPU}
	if d := now.Sub(h.mark.at); d >= loudWindow || last && d >= loudWindow/4 {
		h.worst = max(h.worst, others(h.mark, p))
		h.mark = p
	}
	if last {
		j.Noise, j.Disturbed = h.verdict(p, j.Slowed)
	}
}

// verdict says in plain words how far the numbers can be trusted.
func (h *hearing) verdict(end point, slowed bool) (text string, disturbed bool) {
	if end.at.Sub(h.start.at) < 2*time.Second {
		text = "This ran alone, but too briefly to tell what else the PC did."
	} else {
		mean := others(h.start, end)
		text = fmt.Sprintf("This ran alone. Other programs used %.0f%% of the PC on average, %.0f%% at most.", mean*100, max(mean, h.worst)*100)
		disturbed = mean > tooLoud
	}
	if h.gpu >= 20 {
		text += fmt.Sprintf(" The graphics card was already %d%% busy before it started, which matters for frame times.", h.gpu)
	}
	if slowed {
		text += " A demanding app was running, so it was slowed down."
		disturbed = true
	} else if h.here {
		text += " Somebody may have used the PC meanwhile."
	}
	if disturbed {
		text += " Don't rely on these numbers: run it again when the PC is quiet."
	}
	return text, disturbed
}
