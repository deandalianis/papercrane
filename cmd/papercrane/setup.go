package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/deandalianis/papercrane/internal/client"
	"github.com/deandalianis/papercrane/internal/config"
	"github.com/deandalianis/papercrane/internal/startup"
)

// ask puts a yes or no question. Enter means yes.
func ask(in *bufio.Reader, out io.Writer, question string) (bool, error) {
	for {
		fmt.Fprintf(out, "%s [Y/n] ", question)
		line, err := in.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		case "":
			if err == nil {
				return true, nil
			}
		}
		if err != nil { // nobody is there to answer
			return false, errors.New("setup asks questions; run it in a terminal, or take every suggestion with: papercrane setup --yes")
		}
	}
}

// guided installs papercrane step by step. It asks everything first, and only what
// hasn't been decided before, so it can also be used for an update.
func guided(args []string) int {
	in := bufio.NewReader(os.Stdin)
	var unanswered error
	// decided is for what the user chose before: that stays as it is.
	yes := func(what string, decided bool, question string) bool {
		if decided || unanswered != nil || config.Chosen(what) {
			return false
		}
		answer := true
		if !slices.Contains(args, "--yes") {
			answer, unanswered = ask(in, os.Stdout, question)
		}
		return answer
	}
	cfg, err := config.Load(config.Default(16))
	if err != nil {
		return fail(err)
	}
	fmt.Print("This sets up papercrane, one queue for the builds and tests of all your Claude Code sessions.\n\n")
	managed := cfg.AllProjects || len(cfg.Projects) > 0
	all := yes("projects", managed, "Queue the builds of all your projects? With no, you turn them on one by one.")
	auto := yes("startup", startup.State() != "off", "Start papercrane when you sign in to Windows?")
	if unanswered != nil {
		return fail(unanswered)
	}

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
	config.Choose("projects")
	if all {
		if err := c.Call("POST", "/api/settings", map[string]any{"all_projects": true}, nil); err != nil {
			return fail(err)
		}
	}
	// On already: renew the shortcut, in case it points somewhere else.
	config.Choose("startup")
	if auto || startup.State() == "on" {
		if err := startup.Set(true); err != nil {
			fmt.Println("papercrane won't start with Windows:", err)
		} else {
			fmt.Println("papercrane starts when you sign in. To change that: papercrane startup off")
		}
	}
	if err := startup.AddPage(); err != nil {
		fmt.Println("The Start menu has no entry for papercrane:", err)
	} else if startup.State() != "" {
		fmt.Println("The status page is in the Start menu as papercrane.")
	}
	fmt.Println("\nDone. Two things are left:")
	if !managed && !all {
		fmt.Println("- Turn on a project, in a new terminal: papercrane enable <project folder>")
	} else {
		fmt.Println("- Open a new terminal if you want to type papercrane commands.")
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
			return fail(fmt.Errorf("use: papercrane startup on, or: papercrane startup off"))
		}
		if err := startup.Set(args[0] == "on"); err != nil {
			return fail(err)
		}
	}
	fmt.Println(map[string]string{
		"on":  "papercrane starts when you sign in to Windows.",
		"off": "papercrane starts with the first build, not when you sign in.",
		"":    "papercrane starts with the first build. Starting by itself only works on Windows.",
	}[startup.State()])
	return 0
}
