package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/deandalianis/papercrane/internal/rules"
)

// Claude Code checks its permission rules against the command a hook returns,
// not the one Claude wrote. So the rules are checked here first, against the
// original, and the outcome is passed on.

type verdict int

const (
	noRule verdict = iota
	allow
	ask
	deny
)

type permissions struct {
	Allow []string `json:"allow"`
	Ask   []string `json:"ask"`
	Deny  []string `json:"deny"`
}

type settingsFile struct {
	Permissions permissions `json:"permissions"`
	ManagedOnly bool        `json:"allowManagedPermissionRulesOnly"`
}

func readSettings(path string) (settingsFile, bool) {
	var f settingsFile
	b, err := os.ReadFile(path)
	if err != nil {
		return f, false
	}
	return f, json.Unmarshal([]byte(strings.TrimPrefix(string(b), "\ufeff")), &f) == nil
}

// UserSettings is the settings.json that applies to every project.
func UserSettings() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "settings.json")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".claude", "settings.json")
}

// Chat returns the session this command runs in and its transcript, if Claude Code
// started it.
func Chat() (session, transcript string) {
	session = os.Getenv("CLAUDE_CODE_SESSION_ID")
	if !sessionID.MatchString(session) {
		return "", ""
	}
	if found, _ := filepath.Glob(filepath.Join(filepath.Dir(UserSettings()), "projects", "*", session+".jsonl")); len(found) > 0 {
		transcript = found[0]
	}
	return session, transcript
}

var sessionID = regexp.MustCompile(`^[\w-]+$`)

func gather(dirs, extra []string) permissions {
	var all permissions
	managedOnly := false
	add := func(path string, managed bool) {
		f, ok := readSettings(path)
		if !ok {
			return
		}
		if managed && f.ManagedOnly {
			managedOnly = true
		}
		if managed || !managedOnly {
			all.Allow = append(all.Allow, f.Permissions.Allow...)
		}
		all.Ask = append(all.Ask, f.Permissions.Ask...)
		all.Deny = append(all.Deny, f.Permissions.Deny...)
	}
	base := "/etc/claude-code"
	if runtime.GOOS == "windows" {
		base = `C:\Program Files\ClaudeCode`
	}
	add(filepath.Join(base, "managed-settings.json"), true)
	drops, _ := filepath.Glob(filepath.Join(base, "managed-settings.d", "*.json"))
	for _, d := range drops {
		add(d, true)
	}
	add(UserSettings(), false)
	seen := map[string]bool{}
	for _, d := range dirs {
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		add(filepath.Join(d, ".claude", "settings.json"), false)
		add(filepath.Join(d, ".claude", "settings.local.json"), false)
	}
	for _, e := range extra {
		add(e, false)
	}
	return all
}

func pattern(rule, tool string) *regexp.Regexp {
	flags := "(?s)"
	if tool == "PowerShell" {
		flags = "(?is)"
	}
	if rule == tool {
		return regexp.MustCompile("")
	}
	body, ok := strings.CutPrefix(rule, tool+"(")
	if !ok || !strings.HasSuffix(body, ")") {
		return nil
	}
	body = strings.TrimSuffix(body, ")")
	if p, ok := strings.CutSuffix(body, ":*"); ok {
		body = p + " *"
	}
	if p, ok := strings.CutSuffix(body, " *"); ok && !strings.Contains(p, "*") {
		return regexp.MustCompile(flags + "^" + regexp.QuoteMeta(p) + `(\s.*)?$`)
	}
	parts := strings.Split(body, "*")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	return regexp.MustCompile(flags + "^" + strings.Join(parts, ".*") + "$")
}

func matches(list []string, tool string, forms ...string) bool {
	for _, r := range list {
		re := pattern(strings.TrimSpace(r), tool)
		if re == nil {
			continue
		}
		for _, f := range forms {
			if re.MatchString(f) {
				return true
			}
		}
	}
	return false
}

var (
	wrappers = regexp.MustCompile(`^(?:(?:time|nohup|command|builtin|nice(?:\s+-n\s*\S+)?|stdbuf(?:\s+-\S+)+|timeout(?:\s+-\S+)*\s+[\d.]+[smhd]?)\s+)+`)
	quiet    = regexp.MustCompile(`\s*(?:2>&1|[12&]?>\s*(?:/dev/null|\$null))`)
	filters  = regexp.MustCompile(`^(tail|head|grep|wc|select-object|select-string|select)\b[^/\\]*$`)
	harmless = regexp.MustCompile(`^(echo|pwd|true)\b`)
	localCd  = regexp.MustCompile(`(?i)^(cd|pushd|set-location|sl)\s+["']?[\w.@-][^"':~$]*["']?$`)
)

// judge applies the rules the way Claude Code does. A block on any part of the
// command wins, while an allow must cover every part.
func judge(p permissions, tool, cmd, shell string) verdict {
	segs := rules.Split(cmd, shell)
	covered := len(segs) > 0 && !strings.ContainsAny(cmd, "`") && !strings.Contains(cmd, "$(") && !strings.Contains(cmd, "<(")
	result := noRule
	prev := ""
	for _, s := range segs {
		plain := strings.TrimSpace(quiet.ReplaceAllString(s.Text, ""))
		bare := wrappers.ReplaceAllString(plain, "")
		forms := []string{s.Text, plain, bare, rules.Normalize(s.Text), strings.TrimLeft(plain, "( ")}
		if matches(p.Deny, tool, forms...) {
			return deny
		}
		if matches(p.Ask, tool, forms...) {
			result = ask
		}
		ok := matches(p.Allow, tool, plain, bare)
		ok = ok || prev == "|" && filters.MatchString(strings.ToLower(plain)) || harmless.MatchString(plain)
		ok = ok || localCd.MatchString(plain) && !strings.Contains(plain, "..")
		if strings.Contains(plain, ">") || !ok {
			covered = false
		}
		prev = s.Op
	}
	if matches(p.Deny, tool, cmd) {
		return deny
	}
	if result == ask || matches(p.Ask, tool, cmd) {
		return ask
	}
	if covered {
		return allow
	}
	return noRule
}
