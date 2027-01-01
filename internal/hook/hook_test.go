package hook

import "testing"

func TestOptionsLeaveTheCommandWhole(t *testing.T) {
	for cmd, want := range map[string]string{
		"DEANERY_FIRST=1 go test ./...":                           "go test ./...",
		"export DEANERY_FIRST=1 && go vet ./... && go test ./...": "go vet ./... && go test ./...",
		"export DEANERY_FIRST=1 DEANERY_FRESH=1; npm test":        "npm test",
		"cd web && export DEANERY_QUIET=1 && npm test":            "cd web && npm test",
		"$env:DEANERY_FRESH=1; npm test":                          "npm test",
		"export CI=1 && DEANERY_FIRST='1' npm test":               "export CI=1 && npm test",
	} {
		if got := options.ReplaceAllString(cmd, ""); got != want {
			t.Errorf("%q became %q", cmd, got)
		}
	}
}
