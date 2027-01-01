package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/deandalianis/buildq/internal/client"
	"github.com/deandalianis/buildq/internal/config"
	"github.com/deandalianis/buildq/internal/startup"
)

// ask puts a yes or no question. Enter and a closed input mean yes.
func ask(in *bufio.Reader, out io.Writer, question string) bool {
	for {
		fmt.Fprintf(out, "%s [Y/n] ", question)
		line, err := in.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "", "y", "yes":
			return true
		case "n", "no":
			return false
		}
		if err != nil {
			return true
		}
	}
}

// guided installs buildq step by step. It asks everything first, and only what
// hasn't been decided before, so it can also be used for an update.
func guided(args []string) int {
	in := bufio.NewReader(os.Stdin)
	yes := func(question string) bool {
		if slices.Contains(args, "--yes") {
			return true
		}
		return ask(in, os.Stdout, question)
	}
	cfg, err := config.Load(config.Default(16))
	if err != nil {
		return fail(err)
	}
	fmt.Print("This sets up buildq, one queue for the builds and tests of all your Claude Code sessions.\n\n")
	managed := cfg.AllProjects || len(cfg.Projects) > 0
	all := !managed && yes("Queue the builds of all your projects? With no, you turn them on one by one.")
	auto := startup.State() == "off" && yes("Start buildq when you sign in to Windows?")

	fmt.Println("\nChecking that limits and measuring work on this PC ...")
	if code := selftest(); code != 0 {
		return fail(fmt.Errorf("this PC failed the check above, so nothing was installed"))
	}
	fmt.Println()
	if code := place(!slices.Contains(args, "--no-path")); code != 0 {
		return code
	}
	c, err := client.Connect(true)
	if err != nil {
		return fail(err)
	}
	if all {
		if err := c.Call("POST", "/api/settings", map[string]any{"all_projects": true}, nil); err != nil {
			return fail(err)
		}
	}
	if auto {
		if err := startup.Set(installed(), true); err != nil {
			fmt.Println("buildq won't start with Windows:", err)
		} else {
			fmt.Println("buildq starts when you sign in. To change that: buildq startup off")
		}
	}
	if err := startup.AddPage(installed()); err != nil {
		fmt.Println("The Start menu has no entry for buildq:", err)
	} else if startup.State() != "" {
		fmt.Println("The status page is in the Start menu as buildq.")
	}
	fmt.Println("\nDone. Two things are left:")
	if !managed && !all {
		fmt.Println("- Turn on a project, in a new terminal: buildq enable <project folder>")
	} else {
		fmt.Println("- Open a new terminal if you want to type buildq commands.")
	}
	fmt.Println("- Restart your Claude Code sessions, so that they use the queue.")
	if slices.Contains(args, "--no-page") {
		return 0
	}
	return control("ui", nil)
}

// startupCommand shows or changes whether the service starts with Windows.
func startupCommand(args []string) int {
	if len(args) > 0 {
		if args[0] != "on" && args[0] != "off" {
			return fail(fmt.Errorf("use: buildq startup on, or: buildq startup off"))
		}
		exe := installed()
		if _, err := os.Stat(exe); err != nil && args[0] == "on" {
			return fail(fmt.Errorf("install buildq first: buildq setup"))
		}
		if err := startup.Set(exe, args[0] == "on"); err != nil {
			return fail(err)
		}
	}
	fmt.Println(map[string]string{
		"on":  "buildq starts when you sign in to Windows.",
		"off": "buildq starts with the first build, not when you sign in.",
		"":    "buildq starts with the first build. Starting by itself only works on Windows.",
	}[startup.State()])
	return 0
}
