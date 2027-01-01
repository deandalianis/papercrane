package proc

import (
	"os"
	"testing"
	"time"
	"unsafe"
)

// Sizes from the Windows SDK for 64-bit programs.
func TestStructSizes(t *testing.T) {
	for name, s := range map[string][2]uintptr{
		"JOBOBJECT_EXTENDED_LIMIT_INFORMATION":       {unsafe.Sizeof(extendedLimit{}), 144},
		"JOBOBJECT_BASIC_ACCOUNTING_INFORMATION":     {unsafe.Sizeof(accounting{}), 48},
		"SYSTEM_PROCESS_INFORMATION.WorkingSetSize":  {unsafe.Offsetof(processInfo{}.ws), 144},
		"SYSTEM_PROCESS_INFORMATION.UniqueProcessId": {unsafe.Offsetof(processInfo{}.pid), 80},
		"SYSTEM_PROCESSOR_PERFORMANCE_INFORMATION":   {unsafe.Sizeof(coreTimes{}), 48},
		"MEMORYSTATUSEX": {unsafe.Sizeof(memoryStatus{}), 64},
	} {
		if s[0] != s[1] {
			t.Errorf("%s is %d bytes, want %d", name, s[0], s[1])
		}
	}
}

func TestProcessesFindsThisOne(t *testing.T) {
	for _, p := range Processes() {
		if p.PID == os.Getpid() {
			if p.Name == "" || p.RAM < 1<<20 {
				t.Fatalf("got %+v", p)
			}
			return
		}
	}
	t.Fatal("this process wasn't listed")
}

func TestPresentReadsTheLastInput(t *testing.T) {
	a := Present()
	time.Sleep(300 * time.Millisecond)
	b := Present()
	t.Logf("%+v, then %+v", a, b)
	// Either nobody touched the PC in between, or the clock began again.
	if d := b.Idle - a.Idle; d < 200*time.Millisecond && b.Idle > 400*time.Millisecond {
		t.Errorf("idle went from %s to %s in 0.3 s", a.Idle, b.Idle)
	}
}

func TestGamesCanBeRead(t *testing.T) {
	begun := time.Now()
	g := Games() // empty on a PC without games
	t.Logf("%d games in %s", len(g), time.Since(begun))
	for k, n := range g {
		if k == "" || n == "" {
			t.Errorf("an empty name: %q %q", k, n)
		}
	}
}
