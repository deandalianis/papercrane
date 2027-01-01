package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/deandalianis/papercrane/internal/client"
	"github.com/deandalianis/papercrane/internal/config"
	"github.com/deandalianis/papercrane/internal/proc"
)

// spin keeps every core busy and holds 300 MB, for selftest.
func spin() int {
	hold := make([]byte, 300<<20)
	for i := range hold {
		hold[i] = byte(i)
	}
	for i := 0; i < runtime.NumCPU(); i++ {
		go func() {
			for {
			}
		}()
	}
	time.Sleep(time.Minute)
	runtime.KeepAlive(hold)
	return 0
}

// fair judges how much CPU a build got that would take all it can. spare is how
// many of the cores it could use had nothing to do. On a busy PC it gets less,
// which is how it should be. More than allowed is always wrong.
func fair(allowed, used, spare float64) (ok bool, says string) {
	switch {
	case used > max(allowed*1.2, allowed+0.4):
		return false, ", more than allowed"
	case used >= 0.3:
		return true, ""
	case spare > 0.5:
		return false, fmt.Sprintf(", although %.1f cores were free", spare)
	}
	return true, ". The PC is busy, and this gives way as it should"
}

// reading is what a build has used so far, and what nobody has.
type reading struct {
	at   time.Time
	cpu  time.Duration
	idle []time.Duration
}

func read(g *proc.Group) reading {
	return reading{time.Now(), g.Usage().CPU, proc.Idle()}
}

// since returns the cores used since a, and how many of the last n were idle.
func (b reading) since(a reading, n int) (used, spare float64) {
	took := float64(b.at.Sub(a.at))
	if len(b.idle) == 0 { // unknown, so don't call the PC busy
		spare = float64(n)
	}
	for i := max(0, len(b.idle)-n); i < min(len(a.idle), len(b.idle)); i++ {
		spare += float64(b.idle[i]-a.idle[i]) / took
	}
	return float64(b.cpu-a.cpu) / took, spare
}

func selftest() int {
	fmt.Println("Checking for about 10 seconds. Your running builds aren't affected.")
	root, err := proc.NewRoot()
	if err != nil {
		return fail(err)
	}
	capErr := root.SetCaps(proc.Caps{Cores: 1, LowPriority: true})
	cmd := exec.Command(client.Exe(), "_exec", "-", client.Exe(), "_spin")
	proc.Hide(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return fail(err)
	}
	if err := cmd.Start(); err != nil {
		return fail(err)
	}
	g, err := root.Add(cmd.Process.Pid)
	if err != nil {
		cmd.Process.Kill()
		return fail(err)
	}
	fmt.Fprintln(in, "go")
	// On a busy PC it takes a while to get going.
	for i := 0; i < 20 && g.Usage().PeakRAM < proc.GB/4; i++ {
		time.Sleep(time.Second)
	}
	time.Sleep(time.Second)
	all := runtime.NumCPU()
	a := read(g)
	time.Sleep(4 * time.Second)
	b := read(g)
	gb := float64(g.Usage().PeakRAM) / proc.GB
	quiet := min(2, all)
	quietErr := root.SetCaps(proc.Caps{Cores: float64(quiet), Focus: true})
	time.Sleep(time.Second)
	c := read(g)
	time.Sleep(3 * time.Second)
	d := read(g)
	found := false
	for _, p := range proc.Processes() {
		found = found || p.PID == cmd.Process.Pid && config.SameProgram(p.Name, filepath.Base(client.Exe()))
	}
	g.Close()
	ended := make(chan struct{})
	go func() { cmd.Wait(); close(ended) }()
	killed := false
	select {
	case <-ended:
		killed = true
	case <-time.After(10 * time.Second):
	}
	bad := 0
	report := func(ok bool, what string) {
		mark := "ok      "
		if !ok {
			mark, bad = "PROBLEM ", bad+1
		}
		fmt.Println(mark + what)
	}
	report(gb > 0.25 && gb < 2, fmt.Sprintf("RAM measuring: saw %.2f GB, expected about 0.3", gb))
	used, spare := b.since(a, all)
	if runtime.GOOS == "windows" {
		ok, says := fair(1, used, spare)
		report(ok && capErr == nil, fmt.Sprintf("CPU limit: allowed 1 core of %d, used %.2f%s", all, used, says))
		used, spare = d.since(c, quiet)
		ok, says = fair(float64(quiet), used, spare)
		report(ok && quietErr == nil, fmt.Sprintf("Quiet mode: allowed the last %d cores, used %.2f%s", quiet, used, says))
	} else {
		ok, says := fair(float64(all), used, spare)
		report(ok, fmt.Sprintf("CPU measuring: saw %.2f cores in use%s", used, says))
	}
	report(found, "Seeing which programs run")
	report(killed, "Cancelling ends the whole build")
	if bad > 0 {
		return 1
	}
	return 0
}
