// Package startup keeps buildq's two shortcuts in the Windows Start menu: one that
// opens the status page, and one that starts the service when the user signs in.
// Both are ordinary files, so the user can see them, and Task Manager lists the
// second one under its startup apps.
package startup

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// menu is the folder of the user's Start menu, or "" if there is none.
// BUILDQ_START_MENU replaces it in tests.
func menu() string {
	if d := os.Getenv("BUILDQ_START_MENU"); d != "" {
		return d
	}
	d := os.Getenv("APPDATA")
	if runtime.GOOS != "windows" || d == "" {
		return ""
	}
	return filepath.Join(d, "Microsoft", "Windows", "Start Menu", "Programs")
}

func pageLink() string  { return filepath.Join(menu(), "buildq.lnk") }
func startLink() string { return filepath.Join(menu(), "Startup", "buildq.lnk") }

// State is "on" or "off", or "" where buildq can't start by itself.
func State() string {
	if runtime.GOOS != "windows" || menu() == "" {
		return ""
	}
	if _, err := os.Stat(startLink()); err == nil {
		return "on"
	}
	return "off"
}

// Set makes the service at exe start when the user signs in, or stops that.
func Set(exe string, on bool) error {
	if State() == "" {
		return errors.New("starting by itself only works on Windows")
	}
	if !on {
		return remove(startLink())
	}
	return link(startLink(), exe, "start", "Starts the build queue")
}

// AddPage puts an entry that opens the status page in the Start menu.
func AddPage(exe string) error {
	if State() == "" {
		return nil
	}
	return link(pageLink(), exe, "ui", "Opens the build queue's status page")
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

// link writes a shortcut. Its window starts minimized, because buildq is a
// console program. The values go through the environment, so no quoting is needed.
func link(path, exe, args, about string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", `$ErrorActionPreference='Stop'
$s = (New-Object -ComObject WScript.Shell).CreateShortcut($env:BUILDQ_LINK)
$s.TargetPath = $env:BUILDQ_EXE; $s.Arguments = $env:BUILDQ_ARGS; $s.Description = $env:BUILDQ_ABOUT
$s.WorkingDirectory = Split-Path $env:BUILDQ_EXE; $s.WindowStyle = 7; $s.Save()`)
	cmd.Env = append(os.Environ(), "BUILDQ_LINK="+path, "BUILDQ_EXE="+exe, "BUILDQ_ARGS="+args, "BUILDQ_ABOUT="+about)
	hide(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
		return errors.New("Windows didn't accept the shortcut: " + strings.TrimSpace(first))
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	return nil
}
