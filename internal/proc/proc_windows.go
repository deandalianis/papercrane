package proc

import (
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	k32                  = syscall.NewLazyDLL("kernel32.dll")
	createJobObject      = k32.NewProc("CreateJobObjectW")
	assignProcess        = k32.NewProc("AssignProcessToJobObject")
	setInformation       = k32.NewProc("SetInformationJobObject")
	queryInformation     = k32.NewProc("QueryInformationJobObject")
	terminateJob         = k32.NewProc("TerminateJobObject")
	globalMemoryStatusEx = k32.NewProc("GlobalMemoryStatusEx")
	getSystemTimes       = k32.NewProc("GetSystemTimes")
	getTickCount         = k32.NewProc("GetTickCount")
)

// OwnWindow reports whether the program was opened on its own, such as from
// Explorer, so that its window closes when it ends. Somebody must be able to
// answer in it, so a hidden start by another program doesn't count.
func OwnWindow() bool {
	var mode uint32
	if syscall.GetConsoleMode(syscall.Stdin, &mode) != nil {
		return false
	}
	var ids [2]uint32
	n, _, _ := k32.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&ids[0])), 2)
	return n == 1
}

const (
	classBasicAccounting = 1
	classExtendedLimit   = 9
	classCPURate         = 15
	classFreeze          = 18
	classMemoryUsage     = 28

	limitAffinity      = 0x10
	limitPriorityClass = 0x20
	limitJobMemory     = 0x200
	limitKillOnClose   = 0x2000

	idle        = 0x40
	belowNormal = 0x4000
	normal      = 0x20

	createNoWindow   = 0x08000000
	createBreakaway  = 0x01000000
	createNewGroup   = 0x00000200
	processSetQuota  = 0x0100
	processTerminate = 0x0001
	cpuRateEnable    = 0x1
	cpuRateHardCap   = 0x4
)

type basicLimit struct {
	perProcessTime, perJobTime int64
	flags                      uint32
	minWS, maxWS               uintptr
	activeProcesses            uint32
	affinity                   uintptr
	priority, scheduling       uint32
}
type extendedLimit struct {
	basic                                    basicLimit
	io                                       [6]uint64
	processMemory, jobMemory                 uintptr
	peakProcessMemoryUsed, peakJobMemoryUsed uintptr
}
type accounting struct {
	user, kernel, periodUser, periodKernel int64
	faults, total, active, terminated      uint32
}
type cpuRate struct{ flags, rate uint32 }
type freezeInfo struct {
	flags        uint32
	freeze, swap bool
	_            [2]byte
	high, low    uint32
}
type memoryUsage struct{ now, peak uint64 }
type memoryStatus struct {
	length, load                                     uint32
	totalPhys, availPhys, totalPage, availPage       uint64
	totalVirtual, availVirtual, availExtendedVirtual uint64
}

func set(h syscall.Handle, class uintptr, p unsafe.Pointer, size uintptr) error {
	if r, _, err := setInformation.Call(uintptr(h), class, uintptr(p), size); r == 0 {
		return err
	}
	return nil
}

func query(h syscall.Handle, class uintptr, p unsafe.Pointer, size uintptr) bool {
	r, _, _ := queryInformation.Call(uintptr(h), class, uintptr(p), size, 0)
	return r != 0
}

func newJob() (syscall.Handle, error) {
	r, _, err := createJobObject.Call(0, 0)
	if r == 0 {
		return 0, fmt.Errorf("create job object: %w", err)
	}
	return syscall.Handle(r), nil
}

// Root is the outer job object that holds every build.
type Root struct{ h syscall.Handle }

// NewRoot creates the outer group. If papercrane dies, Windows kills the builds.
func NewRoot() (*Root, error) {
	h, err := newJob()
	if err != nil {
		return nil, err
	}
	return &Root{h}, nil
}

// Caps limits all builds together.
type Caps struct {
	Cores       float64
	RAMBytes    uint64 // 0 means no hard limit
	LowPriority bool
	Focus       bool // stay on the last few cores and yield to everything else
}

// SetCaps takes effect at once, also for jobs that are already running.
func (r *Root) SetCaps(c Caps) error {
	l := extendedLimit{}
	l.basic.flags = limitKillOnClose | limitPriorityClass
	l.basic.priority = normal
	if c.LowPriority {
		l.basic.priority = belowNormal
	}
	if c.Focus {
		l.basic.priority = idle
	}
	if c.RAMBytes > 0 {
		l.basic.flags |= limitJobMemory
		l.jobMemory = uintptr(c.RAMBytes)
	}
	plain := l
	// The mask is always set, so that leaving focus gives the cores back.
	if n := runtime.NumCPU(); n < 64 {
		l.basic.flags |= limitAffinity
		l.basic.affinity = uintptr(1)<<n - 1
		if c.Focus {
			k := min(n, max(1, int(c.Cores+0.999)))
			l.basic.affinity &^= uintptr(1)<<(n-k) - 1
		}
	}
	if set(r.h, classExtendedLimit, unsafe.Pointer(&l), unsafe.Sizeof(l)) != nil {
		if err := set(r.h, classExtendedLimit, unsafe.Pointer(&plain), unsafe.Sizeof(plain)); err != nil {
			return fmt.Errorf("set limits: %w", err)
		}
	}
	rate := uint32(c.Cores / float64(runtime.NumCPU()) * 10000)
	q := cpuRate{cpuRateEnable | cpuRateHardCap, min(10000, max(1, rate))}
	if err := set(r.h, classCPURate, unsafe.Pointer(&q), unsafe.Sizeof(q)); err != nil {
		return fmt.Errorf("set CPU cap: %w", err)
	}
	return nil
}

// Group is one build and everything it starts.
type Group struct {
	mu sync.Mutex
	h  syscall.Handle
}

// Add puts a process in a new group nested in the root.
func (r *Root) Add(pid int) (*Group, error) {
	h, err := newJob()
	if err != nil {
		return nil, err
	}
	l := extendedLimit{}
	l.basic.flags = limitKillOnClose
	p, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(pid))
	if err == nil {
		defer syscall.CloseHandle(p)
		err = set(h, classExtendedLimit, unsafe.Pointer(&l), unsafe.Sizeof(l))
	}
	for _, j := range []syscall.Handle{r.h, h} {
		if err != nil {
			break
		}
		if ok, _, e := assignProcess.Call(uintptr(j), uintptr(p)); ok == 0 {
			err = fmt.Errorf("assign to job object: %w", e)
		}
	}
	if err != nil {
		syscall.CloseHandle(h)
		return nil, err
	}
	return &Group{h: h}, nil
}

// Usage reads the group's counters.
func (g *Group) Usage() Usage {
	g.mu.Lock()
	defer g.mu.Unlock()
	var u Usage
	if g.h == 0 {
		return u
	}
	var a accounting
	if query(g.h, classBasicAccounting, unsafe.Pointer(&a), unsafe.Sizeof(a)) {
		u.CPU = time.Duration(a.user+a.kernel) * 100
	}
	var l extendedLimit
	if query(g.h, classExtendedLimit, unsafe.Pointer(&l), unsafe.Sizeof(l)) {
		u.PeakRAM = uint64(l.peakJobMemoryUsed)
	}
	var m memoryUsage
	if query(g.h, classMemoryUsage, unsafe.Pointer(&m), unsafe.Sizeof(m)) {
		u.RAM = m.now
	} else {
		u.RAM = u.PeakRAM
	}
	return u
}

// Freeze stops every process in the group where it is, or lets them all go on.
// They keep their memory, and can still be ended.
func (g *Group) Freeze(on bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.h == 0 {
		return errors.New("it has ended")
	}
	f := freezeInfo{flags: 1, freeze: on}
	return set(g.h, classFreeze, unsafe.Pointer(&f), unsafe.Sizeof(f))
}

// Kill ends every process in the group.
func (g *Group) Kill() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.h != 0 {
		terminateJob.Call(uintptr(g.h), 1)
	}
}

// Close releases the group and ends anything still in it.
func (g *Group) Close() {
	g.Kill()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.h != 0 {
		syscall.CloseHandle(g.h)
		g.h = 0
	}
}

// Hide keeps a job from opening a console window.
func Hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
}

// StartDetached starts a process that outlives the one that called it.
func StartDetached(build func() *exec.Cmd) error {
	cmd := build()
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow | createNewGroup | createBreakaway}
	err := cmd.Start()
	if err != nil {
		// The parent's job object may forbid leaving it.
		cmd = build()
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow | createNewGroup}
		err = cmd.Start()
	}
	if err != nil {
		return err
	}
	return cmd.Process.Release()
}

// ReadSystem reads machine-wide RAM and CPU counters.
func ReadSystem() System {
	var s System
	m := memoryStatus{}
	m.length = uint32(unsafe.Sizeof(m))
	if r, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); r != 0 {
		s.TotalRAM, s.FreeRAM = m.totalPhys, m.availPhys
	}
	var idle, kernel, user syscall.Filetime
	if r, _, _ := getSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user))); r != 0 {
		t := func(f syscall.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }
		s.Total = t(kernel) + t(user) // kernel time includes idle time
		s.Busy = s.Total - t(idle)
	}
	return s
}

var (
	ntQuerySystemInformation = syscall.NewLazyDLL("ntdll.dll").NewProc("NtQuerySystemInformation")
	user32                   = syscall.NewLazyDLL("user32.dll")
	enumWindows              = user32.NewProc("EnumWindows")
	getForegroundWindow      = user32.NewProc("GetForegroundWindow")
	getLastInputInfo         = user32.NewProc("GetLastInputInfo")
	isWindowVisible          = user32.NewProc("IsWindowVisible")
	getWindowText            = user32.NewProc("GetWindowTextW")
	getWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	notificationState        = syscall.NewLazyDLL("shell32.dll").NewProc("SHQueryUserNotificationState")
)

type processInfo struct {
	next, threads    uint32
	privateWS        int64
	faults, highest  uint32
	cycles           uint64
	create           int64
	user, kernel     int64
	nameLen, nameMax uint16
	name             *uint16
	priority         int32
	pid, parent      uintptr
	handles, session uint32
	key              uintptr
	peakVirtual      uintptr
	virtual          uintptr
	pageFaults       uint32
	peakWS, ws       uintptr
}

var processBuf = make([]byte, 1<<20)

// Processes lists every process from one system call. It never opens the
// processes themselves, which games with anti-cheat software may dislike.
func Processes() []Process {
	const mismatch = 0xC0000004
	for {
		var need uint32
		r, _, _ := ntQuerySystemInformation.Call(5, uintptr(unsafe.Pointer(&processBuf[0])), uintptr(len(processBuf)), uintptr(unsafe.Pointer(&need)))
		if uint32(r) == mismatch && len(processBuf) < 64<<20 {
			processBuf = make([]byte, max(len(processBuf)*2, int(need)+1<<16))
			continue
		}
		if r != 0 {
			return nil
		}
		break
	}
	var out []Process
	for at := 0; at+int(unsafe.Sizeof(processInfo{})) <= len(processBuf); {
		p := (*processInfo)(unsafe.Pointer(&processBuf[at]))
		if p.name != nil {
			out = append(out, Process{Name: syscall.UTF16ToString(unsafe.Slice(p.name, p.nameLen/2)), PID: int(p.pid),
				RAM: uint64(p.ws), CPU: time.Duration(p.user+p.kernel) * 100})
		}
		if p.next == 0 {
			break
		}
		at += int(p.next)
	}
	return out
}

type coreTimes struct {
	idle, kernel, user, dpc, interrupt int64
	interrupts                         uint32
}

// Idle returns how long each core has had nothing to do, since the PC started.
func Idle() []time.Duration {
	const class = 8 // SystemProcessorPerformanceInformation
	buf := make([]coreTimes, runtime.NumCPU())
	var got uint32
	r, _, _ := ntQuerySystemInformation.Call(class, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))*unsafe.Sizeof(buf[0]), uintptr(unsafe.Pointer(&got)))
	if r != 0 {
		return nil
	}
	out := make([]time.Duration, int(got)/int(unsafe.Sizeof(buf[0])))
	for i := range out {
		out[i] = time.Duration(buf[i].idle) * 100
	}
	return out
}

var (
	windowMu   sync.Mutex
	windowList []Window
	windowCall = sync.OnceValue(func() uintptr {
		return syscall.NewCallback(func(h, _ uintptr) uintptr {
			if v, _, _ := isWindowVisible.Call(h); v == 0 {
				return 1
			}
			var text [256]uint16
			if n, _, _ := getWindowText.Call(h, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text))); n == 0 {
				return 1
			}
			var pid uint32
			getWindowThreadProcessID.Call(h, uintptr(unsafe.Pointer(&pid)))
			windowList = append(windowList, Window{Title: syscall.UTF16ToString(text[:]), PID: int(pid)})
			return 1
		})
	})
)

// Windows lists programs with a visible window.
func Windows() []Window {
	windowMu.Lock()
	defer windowMu.Unlock()
	windowList = nil
	enumWindows.Call(windowCall(), 0)
	return windowList
}

// Present looks for signs of somebody at the PC.
func Present() Presence {
	const notPresent, busy, d3dFullScreen, presentation = 1, 2, 3, 4
	var p Presence
	var s int32
	if r, _, _ := notificationState.Call(uintptr(unsafe.Pointer(&s))); r == 0 {
		p.Locked = s == notPresent
		p.Exclusive = s == d3dFullScreen
		p.Fullscreen = s == busy || s == d3dFullScreen || s == presentation
	}
	if h, _, _ := getForegroundWindow.Call(); h != 0 {
		var pid uint32
		getWindowThreadProcessID.Call(h, uintptr(unsafe.Pointer(&pid)))
		p.Front = int(pid)
	}
	last := struct{ size, tick uint32 }{size: 8}
	if r, _, _ := getLastInputInfo.Call(uintptr(unsafe.Pointer(&last))); r != 0 {
		now, _, _ := getTickCount.Call()
		// Both wrap around after 49 days, and so does the difference.
		if d := int32(uint32(now) - last.tick); d > 0 {
			p.Idle = time.Duration(d) * time.Millisecond
		}
	}
	return p
}

// Games returns the games that Windows has recognized on this PC, by file name.
// Windows adds one when it first runs. The list is only read, and no game is
// ever opened, because anti-cheat software may react to that.
func Games() map[string]string {
	text := func(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }
	var root syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, text(`System\GameConfigStore\Children`), 0, syscall.KEY_READ, &root) != nil {
		return nil
	}
	defer syscall.RegCloseKey(root)
	var paths []string
	for i := uint32(0); ; i++ {
		var name [256]uint16
		n := uint32(len(name))
		if syscall.RegEnumKeyEx(root, i, &name[0], &n, nil, nil, nil, nil) != nil {
			return gameNames(paths)
		}
		var k syscall.Handle
		if syscall.RegOpenKeyEx(root, &name[0], 0, syscall.KEY_READ, &k) != nil {
			continue
		}
		var path [1024]uint16
		size, kind := uint32(unsafe.Sizeof(path)), uint32(0)
		if syscall.RegQueryValueEx(k, text("MatchedExeFullPath"), nil, &kind, (*byte)(unsafe.Pointer(&path[0])), &size) == nil && kind == syscall.REG_SZ {
			paths = append(paths, syscall.UTF16ToString(path[:]))
		}
		syscall.RegCloseKey(k)
	}
}
