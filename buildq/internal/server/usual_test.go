package server

import "testing"

func runs(rule string, cpus ...float64) []*Job {
	var list []*Job
	for _, c := range cpus {
		list = append(list, &Job{Main: `D:\a`, Rule: rule, State: Passed, PeakGB: 1, AvgCPU: c})
	}
	return list
}

func TestANewCommandAsksForWhatItsToolUsuallyTakes(t *testing.T) {
	odd := func(change func(*Job)) []*Job {
		list := runs("gradle", 9, 9, 9)
		for _, j := range list {
			change(j)
		}
		return append(list, runs("gradle", 2, 2, 2)...)
	}
	for _, c := range []struct {
		name string
		past []*Job
		want float64
	}{
		{"nothing known", nil, 4},
		{"too few runs to tell", runs("gradle", 2, 2), 4},
		{"covers three runs in four", runs("gradle", 9, 2.6, 2.2, 2.1), 3},
		{"a tool that takes more than the guess", runs("gradle", 9, 10, 11, 12), 11},
		{"never under half the guess", runs("gradle", 0.5, 0.5, 0.5), 2},
		{"only the latest 20 runs count", append(runs("gradle", 9, 9, 9, 9, 9, 9, 9, 9, 9, 9), runs("gradle", 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3)...), 3},
		{"another tool", runs("dotnet", 9, 9, 9), 4},
		{"another project", odd(func(j *Job) { j.Main = `D:\b` }), 2},
		{"failed runs", odd(func(j *Job) { j.State = Failed }), 2},
		{"slowed runs", odd(func(j *Job) { j.Slowed = true }), 2},
		{"Docker runs", odd(func(j *Job) { j.Docker = true }), 2},
		{"runs that weren't measured", odd(func(j *Job) { j.PeakGB = 0 }), 2},
	} {
		if got := usualCPU(c.past, `D:\a`, "gradle", 4); got != c.want {
			t.Errorf("%s: got %g, want %g", c.name, got, c.want)
		}
	}
}

func TestQueuedByHandKeepsItsNumbers(t *testing.T) {
	// These commands have nothing in common, and may name their own cores.
	if got := usualCPU(runs("manual", 1, 1, 1), `D:\a`, "manual", 4); got != 4 {
		t.Errorf("got %g", got)
	}
}
