package sched

import (
	"fmt"
	"time"
)

// Settling is why a quiet run still waits once nothing else runs.
const Settling = "waits a few seconds until the PC is quiet"

// alone decides about quiet runs, which measure performance: nothing else may
// run next to one. If it has nothing to say, done is false and rest holds the
// jobs that the usual rules decide about.
func alone(now time.Time, lim Limits, running, queued []Job) (id int, why map[int]string, rest []Job, done bool) {
	why = map[int]string{}
	behind := func(list []Job, reason string) {
		for _, j := range list {
			if why[j.ID] = reason; j.Held {
				why[j.ID] = "on hold"
			}
		}
	}
	for _, r := range running {
		if r.Quiet {
			behind(queued, fmt.Sprintf("job %d measures performance and runs alone", r.ID))
			return 0, why, nil, true
		}
	}
	var ready []Job
	top := 0 // the highest priority of the other jobs
	for _, j := range queued {
		switch {
		case !j.Quiet:
			rest = append(rest, j)
			if !j.Held && !(j.Docker && lim.NoDocker != "") {
				top = max(top, j.Priority)
			}
		case j.Held:
			why[j.ID] = "on hold"
		case lim.Paused != "":
			why[j.ID] = lim.Paused
		case j.Docker && lim.NoDocker != "":
			why[j.ID] = lim.NoDocker
		case lim.Quiet != "" && j.Priority == 0:
			why[j.ID] = lim.Quiet
		default:
			ready = append(ready, j)
		}
	}
	if len(ready) == 0 {
		return 0, why, rest, false
	}
	pick := ready[0]
	for _, j := range ready {
		if j.Priority > pick.Priority || j.Priority == pick.Priority && j.ID < pick.ID {
			pick = j
		}
	}
	if top > pick.Priority {
		behind(ready, "a bumped job goes first")
		return 0, why, rest, false
	}
	behind(ready, fmt.Sprintf("job %d measures performance and goes first", pick.ID))
	behind(rest, fmt.Sprintf("job %d measures performance and runs alone next", pick.ID))
	delete(why, pick.ID)
	switch {
	case len(running) == 1:
		why[pick.ID] = fmt.Sprintf("runs alone, once job %d ends", running[0].ID)
	case len(running) > 1:
		why[pick.ID] = fmt.Sprintf("runs alone, once %d running jobs end", len(running))
	case !lim.Settled:
		why[pick.ID] = Settling
	case lim.FreeRAM-min(pick.RAM, lim.RAM) < lim.MinFree && now.Sub(pick.Queued) <= lim.RAMWait:
		why[pick.ID] = fmt.Sprintf("PC is low on RAM, %s GB free", num(lim.FreeRAM))
	default:
		return pick.ID, why, nil, true
	}
	return 0, why, nil, true
}
