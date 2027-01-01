package server

import "time"

// A pause can also stop the jobs that already run: they stand still where they
// are, keep their RAM, and go on later as if nothing had happened.

// freezes reports whether a running job should stand still now. Some can't or
// shouldn't, so they run to their end: what runs in Docker is out of reach, an
// agent would lose the connection to its model together with the jobs it waits
// for, and the numbers of a performance test would be worthless.
func (s *Server) freezes(j *Job) bool {
	if j.Docker || j.Strata || j.Parent != 0 || j.Quiet || j.noFreeze || j.cancelled != "" {
		return false
	}
	// A performance test runs alone, so nothing wakes up next to it.
	return s.cfg.Freezes(j.Main) || j.Frozen && s.quietRuns()
}

// freeze stops running jobs or lets them go on, as the settings say. The lock
// must be held.
func (s *Server) freeze(now time.Time) {
	changed := false
	for _, j := range s.jobs {
		if j.State != Running || j.group == nil || s.freezes(j) == j.Frozen {
			continue
		}
		if !j.Frozen {
			s.measure(j, now)
			if j.group.Freeze(true) != nil {
				j.noFreeze = true
				continue
			}
			j.Frozen, j.stillFrom, j.NowCPU = true, now, 0
		} else {
			if j.cancelled == "" && j.group.Freeze(false) != nil {
				continue // the next second tries again
			}
			j.goOn(now)
			j.sampled, j.busyAt, j.recent = now, now, recent{at: now}
			j.recent.raise(j.CPU) // nobody knows yet what it needs next
		}
		changed = true
	}
	if changed {
		s.saveActive()
	}
}

// whyGoesOn explains a running job that doesn't do what a pause asks for.
func (s *Server) whyGoesOn(j *Job) string {
	asked := s.cfg.Freezes(j.Main)
	switch {
	case j.Frozen && !asked:
		return "goes on once the performance test that runs now has ended"
	case j.Frozen || !asked:
		return ""
	case j.Docker:
		return "runs in Docker and can't be paused, so it finishes"
	case j.Strata || j.Parent != 0:
		return "belongs to an agent and can't be paused, so it finishes"
	case j.Quiet:
		return "measures performance, so it finishes before the pause"
	case j.noFreeze:
		return "couldn't be paused, so it finishes"
	}
	return ""
}

// Worked is how long a job ran, up to now if it still runs, without the time it
// stood still. It is for a job from State.
func (j *Job) Worked() time.Duration {
	end := j.Ended
	if end.IsZero() {
		end = time.Now()
	}
	return max(0, end.Sub(j.Started)-time.Duration(j.Still*float64(time.Second)))
}

// goOn ends the time in which the job stood still.
func (j *Job) goOn(now time.Time) {
	if j.Frozen {
		j.Still += now.Sub(j.stillFrom).Seconds()
		j.Frozen = false
	}
}
