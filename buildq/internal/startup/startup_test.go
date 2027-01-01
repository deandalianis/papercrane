package startup

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestShortcuts(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	dir := filepath.Join(t.TempDir(), "Start menu of O'Neil & co")
	t.Setenv("BUILDQ_START_MENU", dir)
	exe := filepath.Join(t.TempDir(), "a folder", "buildq.exe")
	if State() != "off" {
		t.Fatal("on before it was turned on")
	}
	for range 2 { // again is fine
		if err := Set(exe, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := AddPage(exe); err != nil || State() != "on" {
		t.Fatal(State(), err)
	}
	cmd := exec.Command("powershell", "-NoProfile", "-Command", `$s=(New-Object -ComObject WScript.Shell).CreateShortcut($env:L); "$($s.TargetPath)|$($s.Arguments)|$($s.WindowStyle)"`)
	cmd.Env = append(os.Environ(), "L="+startLink())
	out, err := cmd.Output()
	if want := exe + "|start|7"; err != nil || strings.TrimSpace(string(out)) != want {
		t.Fatalf("got %s %v, want %s", out, err, want)
	}
	if err := Set(exe, false); err != nil || State() != "off" {
		t.Fatal("still on", err)
	}
	if _, err := os.Stat(pageLink()); err != nil {
		t.Fatal("turning it off also removed the page's entry")
	}
	for range 2 {
		if err := Remove(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(pageLink()); err == nil {
		t.Fatal("the entry is still there")
	}
}
