package sched

import (
	"strings"
	"testing"
	"time"
)

func TestQuietRunsAlone(t *testing.T) {
	l := lim()
	l.Settled = true
	q := job(3, "a", 1, 1)
	q.Quiet = true
	other := job(4, "b", 1, 1)
	want := func(name string, id, got int, why map[int]string, reasons map[int]string) {
		t.Helper()
		if got != id {
			t.Errorf("%s: started %d, want %d (%v)", name, got, id, why)
		}
		for k, s := range reasons {
			if !strings.Contains(why[k], s) {
				t.Errorf("%s: job %d waits because %q, want %q", name, k, why[k], s)
			}
		}
	}
	both := []Job{other, q}

	id, why := Next(t0, l, []Job{job(1, "c", 1, 1)}, both, nil)
	want("a build runs", 0, id, why, map[int]string{3: "once job 1 ends", 4: "runs alone next"})
	id, why = Next(t0, l, nil, both, nil)
	want("nothing runs", 3, id, why, nil)
	id, why = Next(t0, l, []Job{q}, []Job{other}, nil)
	want("it runs", 0, id, why, map[int]string{4: "job 3 measures"})

	s := l
	s.Settled = false
	id, why = Next(t0, s, nil, both, nil)
	want("just ended", 0, id, why, map[int]string{3: Settling})

	s = l
	s.Quiet = "somebody is here"
	id, why = Next(t0, s, nil, both, nil)
	want("somebody is here", 4, id, why, map[int]string{3: "somebody is here"})
	now := q
	now.Priority = 1
	id, why = Next(t0, s, nil, []Job{other, now}, nil)
	want("bumped", 3, id, why, nil)

	first := other
	first.Priority = 1
	id, why = Next(t0, l, nil, []Job{first, q}, nil)
	want("another is bumped", 4, id, why, map[int]string{3: "bumped"})

	s = l
	s.Paused = "queue is paused"
	id, why = Next(t0, s, nil, both, nil)
	want("paused", 0, id, why, map[int]string{3: "paused", 4: "paused"})

	s = l
	s.FreeRAM = 2
	id, why = Next(t0, s, nil, both, nil)
	want("low on RAM", 0, id, why, map[int]string{3: "low on RAM"})
	id, why = Next(t0.Add(11*time.Minute), s, nil, both, nil)
	want("low on RAM for long", 3, id, why, nil)

	held := q
	held.Held = true
	id, why = Next(t0, l, nil, []Job{held, other}, nil)
	want("on hold", 4, id, why, map[int]string{3: "on hold"})
}
