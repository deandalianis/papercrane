package sched

import (
	"strings"
	"testing"
	"time"
)

// A running agent waits for its tests, so nothing may hold them back for longer
// than other builds take.
func TestAgentsNeverWaitForever(t *testing.T) {
	a := job(1, "a", 0.5, 1)
	a.Agent = true
	child := job(2, "a", 2, 2)
	child.Child = true
	l := lim()
	l.Agents, l.Settled = 1, true

	s := l
	s.Paused = "queue is paused"
	plain := job(3, "b", 1, 1)
	if id, why := Next(t0, s, []Job{a}, []Job{plain, child}, nil); id != 2 || why[3] != s.Paused {
		t.Errorf("paused: started %d, %v", id, why)
	}
	s.Hold = "nothing new starts during a game"
	if id, why := Next(t0, s, []Job{a}, []Job{child}, nil); id != 0 || why[2] != s.Hold {
		t.Errorf("a game: started %d, %v", id, why)
	}

	quiet := job(4, "c", 1, 1)
	quiet.Quiet = true
	if id, why := Next(t0, l, []Job{a}, []Job{quiet, plain, child}, nil); id == 0 || id == 4 || !strings.Contains(why[4], "once the agent in job 1 ends") {
		t.Errorf("before a quiet run: started %d, %v", id, why)
	}
	// Others may run as long as the agent does, but no second agent starts.
	l.Agents = 2
	other := job(5, "d", 0.5, 1)
	other.Agent = true
	if id, why := Next(t0, l, []Job{a}, []Job{quiet, other, plain}, nil); id != 3 || !strings.Contains(why[5], "runs alone next") {
		t.Errorf("before a quiet run: started %d, %v", id, why)
	}
	if id, _ := Next(t0, l, nil, []Job{quiet, other, plain}, nil); id != 4 {
		t.Errorf("after the agent, job %d started", id)
	}
	l.Agents = 1

	big := child
	big.CPU, big.RAM = 64, 64
	if id, why := Next(t0, l, []Job{a}, []Job{big}, nil); id != 2 {
		t.Errorf("larger than the budget: started %d, %v", id, why)
	}
	s = l
	s.FreeRAM = 1
	if id, _ := Next(t0.Add(time.Hour), s, []Job{a}, []Job{child}, nil); id != 2 {
		t.Error("low RAM holds it back for good")
	}
	s = l
	s.MaxJobs = 1
	if id, _ := Next(t0, s, []Job{a}, []Job{child}, nil); id != 2 {
		t.Error("the agent took the only place")
	}
}

func TestAgentsTakeTurns(t *testing.T) {
	a, b := job(1, "a", 0.5, 1), job(2, "b", 0.5, 1)
	a.Agent, b.Agent = true, true
	plain := job(3, "c", 1, 1)
	l := lim()
	l.Agents = 1
	// Even after a long wait, the second one holds up no build.
	if id, why := Next(t0.Add(time.Hour), l, []Job{a}, []Job{b, plain}, nil); id != 3 || why[2] != "another agent is running" {
		t.Errorf("started %d, %v", id, why)
	}
	l.Agents = 2
	if id, _ := Next(t0, l, []Job{a}, []Job{b}, nil); id != 2 {
		t.Error("the second one should run too")
	}
	l.Agents = 0
	if id, why := Next(t0, l, nil, []Job{b}, nil); id != 0 || !strings.Contains(why[2], "turned off") {
		t.Errorf("started %d, %v", id, why)
	}
}
