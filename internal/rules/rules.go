package rules

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Rule describes one kind of heavy command and what it costs.
type Rule struct {
	Name    string            `json:"name"`
	Match   string            `json:"match"`
	Exclude string            `json:"exclude,omitempty"`
	CPU     float64           `json:"cpu"`
	RAMGB   float64           `json:"ram_gb"`
	Env     map[string]string `json:"env,omitempty"`
	// Share lets identical commands in different worktrees of a project share
	// one run, when both are on the same commit with no local changes.
	Share bool `json:"share,omitempty"`
	// Reuse marks commands that only check code, so a pass can be repeated
	// without running while nothing has changed.
	Reuse bool `json:"reuse,omitempty"`
	// Check marks commands that test code but always run again. If one fails
	// and then passes on the same code, it is reported as flaky.
	Check bool `json:"check,omitempty"`
	// Quiet marks commands that measure performance. They run alone.
	Quiet bool `json:"quiet,omitempty"`
	// LimitMinutes replaces run_limit_minutes for long jobs.
	LimitMinutes int `json:"limit_minutes,omitempty"`
}

// Defaults are starting guesses. Real measurements replace them after a run.
var Defaults = []Rule{
	{Name: "benchmark", Quiet: true, Match: `^(cargo\s+(\+\S+\s+)?bench|hyperfine|k6\s+run)\b|^go\s+test\s(.*\s)?-(test\.)?bench[ =]`, Exclude: `\s--no-run\b`, CPU: 4, RAMGB: 4, LimitMinutes: 180},
	{Name: "gradle", Match: `^gradlew?\b`, Exclude: `(--version|--status|--stop|\s(tasks|projects|properties|dependencies|help|wrapper)\b)`, CPU: 4, RAMGB: 4,
		Env: map[string]string{"GRADLE_OPTS": "-Dorg.gradle.daemon=false"}},
	{Name: "maven", Match: `^(mvnw?|mvnd)\b`, Exclude: `(\s-v\b|--version|help:|dependency:(tree|list))`, CPU: 3, RAMGB: 3},
	{Name: "node-install", Match: `^(npm|pnpm|yarn|bun)\s+(ci|install|i|add)\b|^(yarn|pnpm install)$`, CPU: 2, RAMGB: 1.5},
	{Name: "browser-tests", Check: true, Match: `^(playwright test|cypress run)\b|^(npm|pnpm|yarn|bun)\s+(run\s+)?\S*(e2e|playwright|cypress)\S*`, CPU: 4, RAMGB: 4},
	{Name: "node-build", Match: `^(npm|pnpm|yarn|bun)\s+(run\s+|run-script\s+)?\S*(build|test|lint|typecheck|type-check|check|compile|coverage|verify|bundle)\S*|^npm t\b|^(vite|next|astro|nuxt|ng|expo) (build|export|test)\b|^(turbo|nx|lerna)\s|^(tsc|eslint|webpack|rollup|vitest|jest|vue-tsc)\b`,
		Exclude: `\s(--init|graph)\b`, CPU: 3, RAMGB: 2.5},
	{Name: "docker", Match: `^docker(-compose)?\s+(.*\s)?(build|bake)\b|^docker(-compose)?\s.*\bup\b.*--build`, Exclude: `\bbuilder?\s+(prune|ls|du)\b`, CPU: 4, RAMGB: 4},
	{Name: "godot", Match: `^godot\S*\s.*(--export|--import|--build-solutions|--headless|--test)`, Exclude: `\s--server\b`, CPU: 4, RAMGB: 4},
	{Name: "blender", Match: `^blender\S*\s.*(-b|--background)\b`, CPU: 6, RAMGB: 6},
	{Name: "cargo", Match: `^cargo\s+(\+\S+\s+)?(build|b|test|t|check|c|clippy|nextest|bench|doc|install)\b`, CPU: 6, RAMGB: 4},
	{Name: "dotnet", Match: `^(dotnet\s+(build|test|publish|restore|pack|msbuild)|msbuild)\b`, CPU: 4, RAMGB: 3,
		Env: map[string]string{"MSBUILDDISABLENODEREUSE": "1"}},
	{Name: "go", Match: `^go\s+(build|test|vet|install|generate)\b`, CPU: 4, RAMGB: 2},
	{Name: "python-tests", Match: `^(pytest|tox|nox)\b`, CPU: 2, RAMGB: 2},
	{Name: "native", Match: `^(make|ninja|cmake\s+--build|ctest|bazel(isk)?\s+(build|test))\b`, CPU: 6, RAMGB: 4},
}

// Commands that never finish must not hold a slot.
var endless = regexp.MustCompile(`(?i)(^(npm|pnpm|yarn|bun)\s+(run\s+)?(\S*:)?(dev|start|serve|watch|preview|storybook)(:\S*)?(\s|$)|\s--watch(All)?(\s|$|=true)|\bbootRun\b|spring-boot:run|quarkus:dev|quarkusDev|^(next|astro|nuxt|vite|ng|expo) (dev|start|serve|preview)\b|^vite$|^(cargo|dotnet) watch\b|--continuous\b)`)
var info = regexp.MustCompile(`(^|\s)(--help|--version|-h)(\s|$)`)
var composeUp = regexp.MustCompile(`^docker(-compose)?\s.*\bup\b`)
var detached = regexp.MustCompile(`\s(-d|--detach|--wait)\b`)

type compiled struct {
	Rule
	match, exclude *regexp.Regexp
}

// Set is a compiled, ordered list of rules. The first match wins.
type Set struct {
	rules    []compiled
	skip     []*regexp.Regexp
	full     string // the project's own test command, normalized
	fullArgs string // and what follows its script
}

func (s *Set) add(r Rule) error {
	if r.Name == "" || r.Match == "" {
		return fmt.Errorf("a rule needs both a name and a match")
	}
	if r.CPU <= 0 || r.RAMGB <= 0 {
		return fmt.Errorf("rule %q needs cpu and ram_gb above 0", r.Name)
	}
	m, err := regexp.Compile(r.Match)
	if err != nil {
		return fmt.Errorf("rule %q: %w", r.Name, err)
	}
	c := compiled{Rule: r, match: m}
	if r.Exclude != "" {
		if c.exclude, err = regexp.Compile(r.Exclude); err != nil {
			return fmt.Errorf("rule %q: %w", r.Name, err)
		}
	}
	s.rules = append(s.rules, c)
	return nil
}

// AddTestCommand queues a project's own test script, such as
// `python tools/run_tests.py`, with any arguments. Commands that another rule
// already covers are left to that rule.
func (s *Set) AddTestCommand(cmd string) error {
	n := Normalize(cmd)
	s.full = strings.Join(strings.Fields(n), " ")
	if n == "" || len(Split(cmd, "bash")) != 1 || s.one(n).Heavy {
		return nil
	}
	var words []string
	for _, w := range strings.Fields(n) {
		if strings.HasPrefix(w, "-") {
			break
		}
		words = append(words, w)
	}
	s.fullArgs = strings.TrimSpace(strings.TrimPrefix(s.full, strings.Join(words, " ")))
	match := "^" + regexp.QuoteMeta(strings.Join(words, " ")) + `(\s|$)`
	if len(words) > 1 && interpreter.MatchString(words[0]) {
		// The script may be named by another path to the same file.
		script := words[1][strings.LastIndexAny(words[1], `/\`)+1:]
		match = `^(python3?|py|node|deno|bun|ruby|perl|bash|sh|pwsh|powershell)\s+(-\S+\s+)*("[^"]*[\\/]|'[^']*[\\/]|(\S*[\\/])?|["'])` + regexp.QuoteMeta(script) + `(["'\s]|$)`
	}
	return s.add(Rule{Name: ownTests, Match: match, Exclude: `\s--list\b`, CPU: 6, RAMGB: 5, LimitMinutes: 180, Check: true})
}

// ownTests is the rule for the test script a project's AGENTS.md names.
const ownTests = "project-tests"

var interpreter = regexp.MustCompile(`^(python3?|py|node|deno|bun|ruby|perl|bash|sh|pwsh|powershell)$`)

// Compile puts custom rules before the defaults. A custom rule that reuses a
// default's name replaces it.
func Compile(custom []Rule, skip []string) (*Set, error) {
	set := &Set{}
	taken := map[string]bool{}
	add := set.add
	for _, r := range custom {
		if err := add(r); err != nil {
			return nil, err
		}
		taken[r.Name] = true
	}
	for _, r := range Defaults {
		if !taken[r.Name] {
			if err := add(r); err != nil {
				return nil, err
			}
		}
	}
	for _, s := range skip {
		re, err := regexp.Compile(s)
		if err != nil {
			return nil, fmt.Errorf("skip %q: %w", s, err)
		}
		set.skip = append(set.skip, re)
	}
	return set, nil
}

// Result says whether to queue a command, and why.
type Result struct {
	Heavy  bool
	Rule   string
	CPU    float64
	RAMGB  float64
	Env    map[string]string
	Share  bool
	Reuse  bool
	Quiet  bool   // it measures performance
	Check  string // the tests or linters it runs, if it does nothing else
	Limit  int
	Prefix string // leading cd/export commands that must stay in the caller's shell
	Rest   string // what the queue runs
	Reason string
	Title  string // the builds and tests in it, in a few words
	Taps   []int  // places in Rest, just after a pipe, where the full output can be copied
	check  bool
	Piped  bool // the last thing Rest runs is a heavy command piped into filters
	Early  bool // the same, but a filter may stop reading, and so end the command, before it is done
}

var keepOutside = regexp.MustCompile(`(?i)^(cd|pushd|export|source|\.|set-location|sl|chdir)\s|^\$env:\w+\s*=`)

// Classify inspects a whole command line.
func (s *Set) Classify(cmd, shell string) Result {
	return s.finish(s.classify(cmd, shell, 0), cmd, shell)
}

// Measure is Classify for a command that is known to measure performance. Such a
// command is queued whatever it is, unless it never ends.
func (s *Set) Measure(cmd, shell string) Result {
	r := s.classify(cmd, shell, 0)
	if !r.Heavy && (r.Reason == nothingHeavy || strings.HasPrefix(r.Reason, skipped)) {
		r = Result{Heavy: true, Rule: "benchmark", CPU: 4, RAMGB: 4, Limit: 180, Reason: "was marked with PAPERCRANE_QUIET=1"}
	}
	r.Quiet = r.Heavy
	return s.finish(r, cmd, shell)
}

const (
	nothingHeavy = "no heavy command found"
	skipped      = "matches a skip pattern: "
)

func (s *Set) finish(r Result, cmd, shell string) Result {
	if !r.Heavy {
		return r
	}
	cut := 0
	for _, seg := range Split(cmd, shell) {
		if !keepOutside.MatchString(seg.Text) || (seg.Op != "&&" && seg.Op != ";" && seg.Op != "\n") {
			break
		}
		cut = seg.End
	}
	r.Prefix, r.Rest = cmd[:cut], strings.TrimSpace(cmd[cut:])
	if r.Title == "" {
		r.Title = clip(plain(r.Rest))
	}
	if r.Quiet { // an old result, or one of another folder, says nothing
		r.Share = false
	} else {
		r.Check, r.Reuse = s.onlyChecks(r.Rest, shell)
	}
	r.Taps, r.Piped, r.Early = s.taps(r.Rest, shell)
	return r
}

var (
	// Filters that read everything they are given.
	readers = regexp.MustCompile(`(?i)^(tail|grep|egrep|rg|wc|cat|tee|sort|uniq|cut|tr|sed|awk|select-object|select|select-string|sls|findstr|out-string|out-host)(\s|$)`)
	// Uses of them that stop early, which can end the command before them.
	hasty = regexp.MustCompile(`(?i)^(?:(?:e?grep|rg)\b.*\s(?:-[a-z]*[qlm]|--(?:quiet|silent|max-count|files))|sed\b.*q|awk\b.*exit|tail\b.*\s(?:-[a-z]*f|--follow)|se?l\S*\b.*\s-(?:f|i|q|li|w))`)
	// Commands that would show the copying.
	pipePlaces = regexp.MustCompile(`PIPESTATUS\[[^0]|PIPESTATUS\}|\bset\s+-\w*x|\bxtrace\b`)
)

// taps finds where the output of a heavy command goes into filters, so that a
// failure can be explained from all of it.
func (s *Set) taps(cmd, shell string) (at []int, last, early bool) {
	if pipePlaces.MatchString(cmd) {
		return nil, false, false
	}
	segs := Split(cmd, shell)
	for i := 0; i < len(segs); i++ {
		if segs[i].Op != "|" {
			continue
		}
		first, end := i, i+1
		for end < len(segs)-1 && segs[end].Op == "|" {
			end++
		}
		i = end
		if end >= len(segs) || !s.one(Normalize(segs[first].Text)).Heavy {
			continue
		}
		ok, known := true, true
		for _, f := range segs[first+1 : end+1] {
			n := strings.TrimRight(f.Text, ") \t")
			reads := readers.MatchString(n)
			ok = ok && reads && !hasty.MatchString(n)
			known = known && (reads || filters.MatchString(strings.ToLower(n)))
		}
		final := end == len(segs)-1
		if ok {
			at, last = append(at, segs[first].End), final
		} else {
			early = known && final
		}
	}
	return at, last, early
}

var (
	quiet   = regexp.MustCompile(`\s*(?:2>&1|[12&]?>\s*(?:/dev/null|\$null))`)
	filters = regexp.MustCompile(`^(tail|head|grep|wc|select-object|select-string|select)\b[^/\\]*$`)
	// Tests, linters and type checks. Builds are left out, because their output
	// files may be gone even when the code is the same.
	checks = regexp.MustCompile(`^(npm|pnpm|yarn|bun)\s+(run\s+|run-script\s+)?(t|test|lint|typecheck|type-check|check|types)([:-]\S+)?(\s|$)` +
		`|^(vitest|jest|eslint|pytest|tox|nox)\b|^(tsc|vue-tsc)\b.*--noEmit` +
		`|^gradlew?(\s+(--tests\s+\S+|-\S+|(:?[\w-]+:)*(test|check|lint\w*|detekt|ktlintCheck|spotlessCheck)))+$` +
		`|^mvnw?(\s+(-\S+|test))+$|^cargo\s+(test|check|clippy|nextest run)\b|^go\s+(test|vet)\b|^dotnet\s+test\b`)
	// Tests that no other list has.
	tests = regexp.MustCompile(`^ctest\b|^(make|ninja)\s(.*\s)?(test|check)(\s|$)|^godot\S*\s.*(?i:gdunit|gut_cmdln|--test\b|run_tests)`)
	// These change files, talk to other systems, or ask for a fresh run.
	notChecks = regexp.MustCompile(`(?i)(\s-u\b|--?update|--fix|--write|:fix|:write|e2e|integration|smoke|playwright|cypress|bench|--lf\b|--last-failed|rerun|retry|no-cache|-count\b|--refresh)`)
)

// PowerShell keeps the exit code of the last program, so only its own filters
// leave that of the check alone.
var cmdlets = regexp.MustCompile(`(?i)^(select-object|select|select-string|sls|out-string|out-host)(\s|$)`)

// What can stand in front of a command and change how its result comes out.
var lead = regexp.MustCompile(`^(?:[({!\s]|time\s)+`)

// hidden reports whether a check may end in another way than the command does: a
// ! turns it around, and brackets can hide it behind a pipe, as in
// (tests | tail). Which brackets do is hard to tell, so a pipe and brackets
// together always count. The check then simply runs again.
func hidden(segs []Segment, shell string) bool {
	pipe, brackets := shell != "bash", false
	for _, seg := range segs {
		front := lead.FindString(seg.Text)
		if strings.Contains(front, "!") || strings.Contains(seg.Text, "$'") {
			return true
		}
		pipe = pipe || seg.Op == "|"
		brackets = brackets || strings.ContainsAny(front, "({")
	}
	return pipe && brackets
}

// onlyChecks returns the checks a command runs, without filters after them, or
// nothing if it does anything else. reuse says whether a pass may be repeated.
func (s *Set) onlyChecks(cmd, shell string) (check string, reuse bool) {
	plain := quiet.ReplaceAllString(cmd, "")
	if strings.ContainsAny(plain, "<>`") || strings.Contains(plain, "$(") {
		return "", false
	}
	segs := Split(plain, shell)
	if hidden(segs, shell) {
		return "", false
	}
	reuse = true
	var names []string
	prev := "&&"
	for _, seg := range segs {
		n := Normalize(seg.Text)
		switch prev {
		case "|":
			if shell == "powershell" && (hasty.MatchString(n) || !cmdlets.MatchString(n)) || seg.Op != "|" && seg.Op != "" {
				return "", false // how the check ended can't be known
			}
			if !filters.MatchString(strings.ToLower(n)) {
				if reuse = false; !readers.MatchString(n) {
					return "", false
				}
			}
		case "&&":
			r := s.one(n)
			known := r.Reuse || checks.MatchString(n)
			if !r.Heavy || !known && !r.check && !tests.MatchString(n) {
				return "", false
			}
			reuse = reuse && known && !notChecks.MatchString(n)
			names = append(names, strings.Join(strings.Fields(seg.Text), " "))
		default:
			return "", false
		}
		prev = seg.Op
	}
	if prev != "" {
		return "", false
	}
	return strings.Join(names, " && "), reuse
}

func (s *Set) classify(cmd, shell string, depth int) Result {
	res := Result{Reason: nothingHeavy}
	var titles []string
	for _, seg := range Split(cmd, shell) {
		n := Normalize(seg.Text)
		for _, re := range s.skip {
			if re.MatchString(n) {
				return Result{Reason: skipped + re.String()}
			}
		}
		if endless.MatchString(n) || (composeUp.MatchString(n) && !detached.MatchString(n)) {
			return Result{Reason: "looks like a server or watcher that never finishes: " + n}
		}
		var hit Result
		if script, sh, ok := inner(seg.Text); ok && depth < 3 {
			hit = s.classify(script, sh, depth+1)
			if !hit.Heavy && strings.HasPrefix(hit.Reason, "looks like") {
				return hit
			}
		} else {
			hit = s.one(n)
		}
		if !hit.Heavy {
			continue
		}
		if seg.Op == "&" {
			return Result{Reason: "runs in the background inside the shell"}
		}
		if !slices.Contains(titles, hit.Title) {
			titles = append(titles, hit.Title)
		}
		if !res.Heavy {
			res = hit
			continue
		}
		// Parts run one after another, so the cost is the largest one.
		if hit.RAMGB > res.RAMGB {
			res.RAMGB, res.Rule = hit.RAMGB, hit.Rule
		}
		res.CPU = max(res.CPU, hit.CPU)
		res.Limit = max(res.Limit, hit.Limit)
		res.Share = res.Share && hit.Share
		res.Quiet = res.Quiet || hit.Quiet
		env := map[string]string{}
		for _, m := range []map[string]string{res.Env, hit.Env} {
			for k, v := range m {
				env[k] = v
			}
		}
		res.Env = env
	}
	res.Title = clip(strings.Join(titles, ", "))
	return res
}

func clip(s string) string {
	const most = 80
	if r := []rune(s); len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return s
}

// Quoted text comes first, so that a > in it isn't read as a redirection.
var redirect = regexp.MustCompile(`"[^"]*"|'[^']*'|\s*(?:\d|&)?>>?(?:&\d|\s*(?:"[^"]*"|'[^']*'|\S+))|\s*<\s*\S+`)

func plain(cmd string) string {
	cmd = redirect.ReplaceAllStringFunc(cmd, func(m string) string {
		if m[0] == '"' || m[0] == '\'' {
			return m
		}
		return ""
	})
	return strings.Join(strings.Fields(cmd), " ")
}

// title names one command. n is normalized, and args are what follows the
// project's own test script.
func (s *Set) title(n, args string, own bool) string {
	n, args = plain(n), plain(args)
	if n == s.full || own && (args == "" || args == s.fullArgs) {
		return "full tests"
	}
	if own {
		return "tests " + args
	}
	return n
}

func (s *Set) one(n string) Result {
	if info.MatchString(n) {
		return Result{}
	}
	for _, r := range s.rules {
		if m := r.match.FindStringIndex(n); m != nil {
			if r.exclude != nil && r.exclude.MatchString(n) {
				if r.Quiet { // not a measurement, but it may still be a build
					continue
				}
				return Result{}
			}
			return Result{Heavy: true, Rule: r.Name, CPU: r.CPU, RAMGB: r.RAMGB, Env: r.Env, Share: r.Share, Reuse: r.Reuse, Quiet: r.Quiet, check: r.Check, Limit: r.LimitMinutes,
				Title: s.title(n, n[m[1]:], r.Name == ownTests), Reason: "matches rule " + r.Name}
		}
	}
	return Result{}
}
