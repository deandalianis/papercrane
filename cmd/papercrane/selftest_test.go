package main

import (
	"strings"
	"testing"
	"time"

	"github.com/deandalianis/papercrane/internal/proc"
)

func TestABusyPCIsNoProblem(t *testing.T) {
	for _, c := range []struct {
		what                 string
		allowed, used, spare float64
		ok                   bool
		says                 string
	}{
		{"as allowed", 2, 1.95, 0, true, ""},
		{"part of it", 2, 0.9, 0.4, true, ""},
		{"starved by other builds at a higher priority", 2, 0.15, 0.02, true, "busy"},
		{"starved completely", 2, 0, 0, true, "busy"},
		{"held back although the cores were free", 2, 0.15, 1.8, false, "free"},
		{"more than allowed", 2, 2.9, 0, false, "more than allowed"},
		{"more than allowed on a busy PC", 1, 1.6, 0, false, "more than allowed"},
	} {
		ok, says := fair(c.allowed, c.used, c.spare)
		if ok != c.ok || !strings.Contains(says, c.says) || (c.says == "") != (says == "") {
			t.Errorf("%s: got %v %q", c.what, ok, says)
		}
	}
}

func TestIdleTimeIsReadPerCore(t *testing.T) {
	a := proc.Idle()
	time.Sleep(300 * time.Millisecond)
	b := proc.Idle()
	if len(a) == 0 || len(a) != len(b) {
		t.Fatalf("got %d and %d cores", len(a), len(b))
	}
	for i := range a {
		if d := b[i] - a[i]; d < 0 || d > 900*time.Millisecond {
			t.Errorf("core %d was idle for %s of 0.3 s", i, d)
		}
	}
}
