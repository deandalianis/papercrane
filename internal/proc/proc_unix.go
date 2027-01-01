//go:build !windows

package proc

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Root has no kernel-level cap outside Windows. The queue still limits starts.
type Root struct{}

// Caps limits all builds together.
type Caps struct {
	Cores       float64
	RAMBytes    uint64
	LowPriority bool
	Focus       bool
}

func NewRoot() (*Root, error)      { return &Root{}, nil }
func (r *Root) SetCaps(Caps) error { return nil }
func Windows() []Window            { return nil }
func Present() Presence            { return Presence{} }
func Games() map[string]string     { return nil }

// Processes lists every process.
func Processes() []Process {
	var out []Process
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		s := string(b)
		open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		f := strings.Fields(s[end+1:])
		if len(f) < 22 {
			continue
		}
		u, _ := strconv.ParseInt(f[11], 10, 64)
		k, _ := strconv.ParseInt(f[12], 10, 64)
		pages, _ := strconv.ParseUint(f[21], 10, 64)
		out = append(out, Process{Name: s[open+1 : end], PID: pid, RAM: pages * uint64(os.Getpagesize()), CPU: time.Duration(u+k) * 10 * time.Millisecond})
	}
	return out
}

// Group is a process group.
type Group struct {
	pgid int
	mu   sync.Mutex
	last Usage
}

func (r *Root) Add(pid int) (*Group, error) { return &Group{pgid: pid}, nil }

func (g *Group) Usage() Usage {
	var ram uint64
	var ticks int64
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
		if len(f) < 22 || f[2] != strconv.Itoa(g.pgid) {
			continue
		}
		for _, i := range []int{11, 12, 13, 14} {
			n, _ := strconv.ParseInt(f[i], 10, 64)
			ticks += n
		}
		pages, _ := strconv.ParseUint(f[21], 10, 64)
		ram += pages * uint64(os.Getpagesize())
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.last.RAM = ram
	g.last.PeakRAM = max(g.last.PeakRAM, ram)
	g.last.CPU = max(g.last.CPU, time.Duration(ticks)*10*time.Millisecond)
	return g.last
}

// Freeze stops every process in the group where it is, or lets them all go on.
func (g *Group) Freeze(on bool) error {
	sig := syscall.SIGCONT
	if on {
		sig = syscall.SIGSTOP
	}
	return syscall.Kill(-g.pgid, sig)
}

func (g *Group) Kill()  { syscall.Kill(-g.pgid, syscall.SIGKILL) }
func (g *Group) Close() { g.Kill() }

func Hide(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func StartDetached(build func() *exec.Cmd) error {
	cmd := build()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// Idle returns how long each core has had nothing to do, since the PC started.
func Idle() []time.Duration {
	var out []time.Duration
	b, _ := os.ReadFile("/proc/stat")
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 6 || !strings.HasPrefix(f[0], "cpu") || f[0] == "cpu" {
			continue
		}
		idle, _ := strconv.ParseInt(f[4], 10, 64)
		wait, _ := strconv.ParseInt(f[5], 10, 64)
		out = append(out, time.Duration(idle+wait)*10*time.Millisecond)
	}
	return out
}

func ReadSystem() System {
	var s System
	b, _ := os.ReadFile("/proc/meminfo")
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		n, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			s.TotalRAM = n * 1024
		case "MemAvailable:":
			s.FreeRAM = n * 1024
		}
	}
	b, _ = os.ReadFile("/proc/stat")
	line, _, _ := strings.Cut(string(b), "\n")
	for i, v := range strings.Fields(line) {
		if n, err := strconv.ParseUint(v, 10, 64); err == nil && i <= 8 {
			s.Total += n
			if i != 4 && i != 5 {
				s.Busy += n
			}
		}
	}
	return s
}

// OwnWindow is only needed on Windows.
func OwnWindow() bool { return false }
