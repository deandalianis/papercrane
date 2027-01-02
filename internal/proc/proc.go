// Package proc starts jobs in groups that can be measured, capped and killed
// as a whole. On Windows it uses nested Job Objects.
package proc

import (
	"regexp"
	"slices"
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

// Presence is what shows whether somebody uses the PC.
type Presence struct {
	Idle       time.Duration // since the last key press or mouse movement; 0 if unknown
	Locked     bool          // or showing the screen saver, or another user's desktop
	Fullscreen bool          // a film, a game or a presentation covers the screen
	Exclusive  bool          // a program has exclusive use of the screen
	Front      int           // the process whose window has the keyboard; 0 if unknown
}

// filmTime is how long something may cover the screen without any input before
// it counts as left running.
const filmTime = 3 * time.Hour

// Away reports whether nobody uses the PC, given how long it may take between
// two inputs.
func (p Presence) Away(after time.Duration) bool {
	if after <= 0 {
		return false
	}
	if p.Fullscreen {
		after = max(after, filmTime)
	}
	return p.Locked || p.Idle >= after
}

// helper matches programs that come with a game but aren't the game.
var helper = regexp.MustCompile(`(?i)launcher|clientux|setup|install|crash|anticheat`)

// gameNames turns the paths of games into file names without .exe, each under
// its name in lower case.
func gameNames(paths []string) map[string]string {
	out := map[string]string{}
	for _, p := range paths {
		n := p[strings.LastIndexAny(p, `\/`)+1:]
		if strings.HasSuffix(strings.ToLower(n), ".exe") {
			n = n[:len(n)-4]
		}
		if n != "" && !helper.MatchString(n) {
			out[strings.ToLower(n)] = n
		}
	}
	return out
}

// VMs are the names of the virtual machine that Docker and WSL run in. Tests
// use another name, so that a real machine on the PC doesn't count.
var VMs = []string{"vmmem", "vmmemwsl"}

// IsVM reports whether a process is such a machine.
func IsVM(name string) bool {
	return slices.Contains(VMs, strings.TrimSuffix(strings.ToLower(name), ".exe"))
}
