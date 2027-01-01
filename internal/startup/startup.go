// Package startup keeps papercrane's two shortcuts in the Windows Start menu: one that
// opens the status page, and one that starts the service when the user signs in.
// Both are ordinary files, so the user can see them, and Task Manager lists the
// second one under its startup apps.
package startup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/deandalianis/papercrane/internal/config"
)

// one keeps two changes from crossing.
var one sync.Mutex

// menu is the folder of the user's Start menu, or "" if there is none.
// PAPERCRANE_START_MENU replaces it in tests.
func menu() string {
	if d := os.Getenv("PAPERCRANE_START_MENU"); d != "" {
		return d
	}
	d := os.Getenv("APPDATA")
	if runtime.GOOS != "windows" || d == "" {
		return ""
	}
	return filepath.Join(d, "Microsoft", "Windows", "Start Menu", "Programs")
}

func pageLink() string  { return filepath.Join(menu(), "papercrane.lnk") }
func startLink() string { return filepath.Join(menu(), "Startup", "papercrane.lnk") }

// State is "on" or "off", or "" where papercrane can't start by itself.
func State() string {
	if runtime.GOOS != "windows" || menu() == "" {
		return ""
	}
	if _, err := os.Stat(startLink()); err != nil || (os.Getenv("PAPERCRANE_START_MENU") == "" && turnedOff(filepath.Base(startLink()))) {
		return "off"
	}
	return "on"
}

// Set makes the installed service start when the user signs in, or stops that.
func Set(on bool) error {
	one.Lock()
	defer one.Unlock()
	if State() == "" {
		return errors.New("starting by itself only works on Windows")
	}
	config.Choose("startup")
	if !on {
		return remove(startLink())
	}
	if err := link(startLink(), "start", "Starts the build queue"); err != nil {
		return err
	}
	if os.Getenv("PAPERCRANE_START_MENU") == "" {
		turnOn(filepath.Base(startLink()))
		if State() != "on" {
			return errors.New("Task Manager has papercrane turned off under Startup apps; turn it on there")
		}
	}
	return nil
}

// AddPage puts an entry that opens the status page in the Start menu.
func AddPage() error {
	if State() == "" {
		return nil
	}
	return link(pageLink(), "ui", "Opens the build queue's status page")
}

// Remove deletes both shortcuts.
func Remove() error {
	if State() == "" {
		return nil
	}
	return errors.Join(remove(pageLink()), remove(startLink()))
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// link writes a shortcut to the installed program, never to a copy that happens
// to run from somewhere else.
func link(path, args, about string) error {
	exe := config.Program()
	if _, err := os.Stat(exe); err != nil {
		return errors.New("papercrane isn't installed yet; run: papercrane setup")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := write(path, exe, args, about); err != nil {
		return fmt.Errorf("Windows didn't accept the shortcut: %w", err)
	}
	return nil
}
