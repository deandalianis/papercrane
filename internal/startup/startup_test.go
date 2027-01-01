package startup

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/deandalianis/papercrane/internal/config"
)

// try prepares a home and a Start menu whose folders have this name.
func try(t *testing.T, name string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	t.Setenv("PAPERCRANE_HOME", filepath.Join(t.TempDir(), name))
	t.Setenv("PAPERCRANE_START_MENU", filepath.Join(t.TempDir(), name))
}

func install(t *testing.T) {
	t.Helper()
	if err := config.WriteFile(config.Program(), []byte("x")); err != nil {
		t.Fatal(err)
	}
}

// same is true for two names of one file: Windows may shorten one (RUNNER~1).
func same(a, b string) bool {
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}

func TestShortcuts(t *testing.T) {
	try(t, "O'Neil & co")
	if Set(true) == nil || State() != "off" {
		t.Fatal("made a shortcut to a program that isn't there")
	}
	install(t)
	for range 2 { // again is fine
		if err := Set(true); err != nil {
			t.Fatal(err)
		}
	}
	if err := AddPage(); err != nil || State() != "on" || !config.Chosen("startup") {
		t.Fatal(State(), err)
	}
	cmd := exec.Command("powershell", "-NoProfile", "-Command", `$s=(New-Object -ComObject WScript.Shell).CreateShortcut($env:L); "$($s.TargetPath)|$($s.Arguments)|$($s.WindowStyle)|$($s.WorkingDirectory)"`)
	cmd.Env = append(os.Environ(), "L="+startLink())
	out, err := cmd.Output()
	got := strings.Split(strings.TrimSpace(string(out)), "|")
	if err != nil || len(got) != 4 || got[1] != "start" || got[2] != "7" ||
		!same(got[0], config.Program()) || !same(got[3], filepath.Dir(config.Program())) {
		t.Fatalf("got %s %v", out, err)
	}
	if err := Set(false); err != nil || State() != "off" {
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

func TestShortcutsInAnyLanguage(t *testing.T) {
	try(t, "Γιώργος 王小明 Łukasz")
	install(t)
	if err := Set(true); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(startLink())
	var want []byte
	for _, u := range utf16.Encode([]rune("Γιώργος 王小明 Łukasz")) {
		want = binary.LittleEndian.AppendUint16(want, u)
	}
	if err != nil || !bytes.Contains(b, want) {
		t.Fatal("the shortcut lost the folder's name", err)
	}
}
