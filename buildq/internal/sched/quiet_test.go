package sched

import (
	"slices"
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

func TestPlaceOfQuietRuns(t *testing.T) {
	l := lim()
	quiet, old, bumped := job(1, "a", 1, 1), job(2, "b", 1, 1), job(3, "c", 1, 1)
	quiet.Quiet, bumped.Priority = true, 1
	now := t0.Add(time.Hour) // all have waited long
	order := func() (ids []int) {
		for _, j := range Order(now, l, nil, []Job{old, quiet, bumped}, nil) {
			ids = append(ids, j.ID)
		}
		return ids
	}
	if got := order(); !slices.Equal(got, []int{3, 1, 2}) {
		t.Errorf("it may start: got %v", got)
	}
	l.Quiet = "somebody is here"
	if got := order(); !slices.Equal(got, []int{3, 2, 1}) {
		t.Errorf("it may not: got %v", got)
	}
	// Estimates don't wait for the PC to settle, and nothing overlaps with it.
	l.Quiet = ""
	in := Starts(now, l, nil, []Job{quiet, old}, nil, map[int]time.Duration{1: time.Minute, 2: time.Minute})
	if in[1] != 0 || in[2] != time.Minute || len(in) != 2 {
		t.Errorf("got %v", in)
	}
}

func TestLowRAMSaysWhereItGoes(t *testing.T) {
	l := lim()
	l.FreeRAM, l.MinFree = 20, 10
	run := job(1, "a", 1, 9)
	run.UsedRAM = 1
	if _, why := Next(t0, l, []Job{run}, []Job{job(2, "b", 1, 4)}, nil); why[2] != "PC is low on RAM: 20 GB free, 10 must stay free and running jobs may still take 8" {
		t.Errorf("got %q", why[2])
	}
}
