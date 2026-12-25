package proc

import (
	"os"
	"testing"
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
