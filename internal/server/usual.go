package server

import (
	"math"
	"sort"

	"github.com/deandalianis/papercrane/internal/config"
)

const (
	usualRuns  = 20 // the latest runs to look at
	usualLeast = 3  // fewer than this say too little
)

// usualCPU returns the cores to set aside for a command that never ran before.
// Agents rarely type the same command twice, so it goes by what the project's
// latest runs of the same tool took: enough for three in four of them.
//
// It stays at or above half the guess. Builds that share a full PC each get less
// CPU, and would otherwise teach it smaller and smaller numbers.
func usualCPU(history []*Job, main, rule string, guess float64) float64 {
	if rule == "manual" {
		return guess // these have nothing in common
	}
	var took []float64
	for i := len(history) - 1; i >= 0 && len(took) < usualRuns; i-- {
		j := history[i]
		if j.Rule == rule && j.State == Passed && j.PeakGB > 0 && !j.Slowed && !j.Docker && config.Same(j.Main, main) {
			took = append(took, j.AvgCPU)
		}
	}
	if len(took) < usualLeast {
		return guess
	}
	sort.Float64s(took)
	most := took[int(math.Ceil(float64(len(took))*0.75))-1]
	return max(guess/2, halfUp(most))
}

// halfUp rounds up to the next half core.
func halfUp(f float64) float64 { return float64(int(f*2+0.999)) / 2 }
