package hook

import (
	"strings"
	"testing"
)

func TestOptions(t *testing.T) {
	note := "cat > note.md <<'END'\nRun it with PAPERCRANE_QUIET=1 npm test\nPAPERCRANE_FIRST=1 npm test\nEND\n"
	for _, c := range []struct{ cmd, want, had string }{
		{"PAPERCRANE_FIRST=1 go test ./...", "go test ./...", "FIRST"},
		{"export PAPERCRANE_FIRST=1 && go vet ./... && go test ./...", "go vet ./... && go test ./...", "FIRST"},
		{"export PAPERCRANE_FIRST=1 PAPERCRANE_FRESH=1; npm test", "npm test", "FIRST FRESH"},
		{"export PAPERCRANE_FIRST=1\nnpm test", "npm test", "FIRST"},
		{"cd web && export PAPERCRANE_QUIET=1 && npm test", "cd web && npm test", "QUIET"},
		{"cd web && PAPERCRANE_QUIET=1 npm test", "cd web && npm test", "QUIET"},
		{"export CI=1 && PAPERCRANE_FIRST='1' npm test", "export CI=1 && npm test", "FIRST"},
		{"CI=1 PAPERCRANE_FIRST=1 A=\"b c\" PAPERCRANE_FRESH=1 npm test", "CI=1 A=\"b c\" npm test", "FIRST FRESH"},
		{"export CI=1 PAPERCRANE_FIRST=1 && npm test", "export CI=1 && npm test", "FIRST"},
		{"(cd web && PAPERCRANE_FIRST=1 npm test)", "(cd web && npm test)", "FIRST"},
		{"(PAPERCRANE_FIRST=1 npm test)", "(npm test)", "FIRST"},
		{"time PAPERCRANE_FIRST=1 npm test", "time npm test", "FIRST"},
		{"env PAPERCRANE_FIRST=1 npm test", "env npm test", "FIRST"},
		{"bash -c \"PAPERCRANE_FIRST=1 npm test\"", "bash -c \"npm test\"", "FIRST"},
		{"$env:PAPERCRANE_FRESH=1; npm test", "npm test", "FRESH"},
		{"$env:PAPERCRANE_FRESH = '1'; npm test", "npm test", "FRESH"},
		// Only mentioned, or switched off:
		{note, note, ""},
		{note + "npm test", note + "npm test", ""},
		{note + "PAPERCRANE_FIRST=1 npm test", note + "npm test", "FIRST"},
		{"echo PAPERCRANE_QUIET=1 npm test", "echo PAPERCRANE_QUIET=1 npm test", ""},
		{"git commit -m \"Explain PAPERCRANE_QUIET=1 and more\"", "git commit -m \"Explain PAPERCRANE_QUIET=1 and more\"", ""},
		{"git commit -m 'PAPERCRANE_QUIET=1 npm test'", "git commit -m 'PAPERCRANE_QUIET=1 npm test'", ""},
		{"PAPERCRANE_QUIET=0 npm test", "PAPERCRANE_QUIET=0 npm test", ""},
	} {
		shell := "bash"
		if strings.HasPrefix(c.cmd, "$env") {
			shell = "powershell"
		}
		got, had := takeOptions(c.cmd, shell)
		var names []string
		for _, n := range []string{"FIRST", "FRESH", "QUIET"} {
			if had[n] {
				names = append(names, n)
			}
		}
		if got != c.want || strings.Join(names, " ") != c.had {
			t.Errorf("%q\n became %q with %v,\n  want %q with %s", c.cmd, got, names, c.want, c.had)
		}
	}
}
