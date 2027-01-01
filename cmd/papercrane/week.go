package main

import (
	"fmt"
	"time"

	"github.com/deandalianis/papercrane/internal/server"
)

// week prints the weekly summary.
func week(w server.Week) {
	t := w.Total
	if w.Since.After(w.From) {
		fmt.Println("Known since", w.Since.Local().Format("Mon 2 Jan 15:04")+".")
	}
	fmt.Printf("Last 7 days: %d %s, %d failed, %s building, %s waiting.\n", t.Jobs, plural(t.Jobs), t.Failed, long(t.Took), long(t.Waited))
	if b := w.Before; b != nil {
		fmt.Printf("The 7 days before: %d %s, %d failed, %s building, %s waiting.\n", b.Jobs, plural(b.Jobs), b.Failed, long(b.Took), long(b.Waited))
	}
	if r := w.Reused; r.Jobs > 0 {
		fmt.Printf("%d checks weren't run again because they had passed on the same code, which saved %s.\n", r.Jobs, long(r.Took))
	}
	if t.Jobs == 0 {
		return
	}
	fmt.Println("\nTime by project:")
	for _, p := range w.Projects {
		fmt.Printf("  %-10s %4d %-4s  %s\n", long(p.Took), p.Jobs, plural(p.Jobs), p.Project)
	}
	fmt.Println("\nBuilds that took the most time:")
	for _, b := range w.Builds {
		fmt.Printf("  %-10s %4d x %-10s %s, %s\n", long(b.Took), b.Jobs, long(b.Took/float64(b.Jobs)), b.Project, b.What)
	}
	if len(w.Failing) > 0 {
		fmt.Println("\nFailed most:")
	}
	for _, b := range w.Failing {
		fmt.Printf("  %3d of %-4d %s, %s\n", b.Failed, b.Jobs, b.Project, b.What)
	}
	if len(w.Tests) > 0 {
		fmt.Println("\nTests that failed more than once:")
	}
	for _, b := range w.Tests {
		fmt.Printf("  %3d times   %s, %s\n", b.Failed, b.Project, b.What)
	}
}

func plural(n int) string {
	if n == 1 {
		return "job"
	}
	return "jobs"
}

// long writes seconds as 45 s, 12 min or 3 h 5 min.
func long(seconds float64) string {
	d := time.Duration(seconds * float64(time.Second)).Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
}
