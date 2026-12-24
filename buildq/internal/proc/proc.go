// Package proc starts jobs in groups that can be measured, capped and killed
// as a whole. On Windows it uses nested Job Objects.
package proc

import (
	"strings"
	"time"
)

// Usage is what a job group has consumed.
type Usage struct {
	RAM     uint64 // bytes now
	PeakRAM uint64
	CPU     time.Duration
}

// System is a snapshot of the whole machine.
type System struct {
	TotalRAM, FreeRAM uint64
	Busy, Total       uint64 // CPU ticks; compare two snapshots
}

const GB = 1 << 30

// Process is one running program.
type Process struct {
	Name string
	PID  int
	RAM  uint64
	CPU  time.Duration
}

// Window is a visible window on the desktop.
type Window struct {
	Title string
	PID   int
}

// IsVM reports whether a process is the virtual machine that Docker and WSL
// run in.
func IsVM(name string) bool {
	n := strings.TrimSuffix(strings.ToLower(name), ".exe")
	return n == "vmmem" || n == "vmmemwsl"
}
