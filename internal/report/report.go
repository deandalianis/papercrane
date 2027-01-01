// Package report finds what matters in the output of a failed build or test.
package report

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// MaxReport is the most bytes a report takes.
	MaxReport = 12_000
	// A log up to this size is shown as it is.
	shortLines, shortBytes = 120, 10_000

	maxDetail = 14 // lines per failure
	maxFull   = 10 // failures shown with their detail
	maxNames  = 60 // more that are only named
	maxClip   = 300
)

// Failure is one failed test, or one error that stopped a build.
type Failure struct {
	Name   string
	Test   bool // a test with a name, not a build error
	Weak   bool // a guess from a general pattern
	Detail []string
	end    int  // the line after what is shown of it
	golang bool // its package comes later in the log
}

// A rule recognises one kind of failure in the output of one tool.
type rule struct {
	hint  string         // a cheap check before the pattern
	start *regexp.Regexp // the first group is the name
	end   *regexp.Regexp // the first line that isn't part of it; nil if it is one line
	keep  *regexp.Regexp // the detail worth showing, if not all of it
	test  bool
	weak  bool
	tail  bool // the end of the detail says the most
	code  bool // a compiler shows the line of code below it
	last  bool // the line that ends it says the most
	noisy bool // what a test printed comes before what went wrong
	under bool // only if a line of dashes follows
}

func re(s string) *regexp.Regexp { return regexp.MustCompile(s) }

// The first rule that matches a line wins.
var rules = []rule{
	// Gradle with JUnit, and gdUnit4.
	{hint: " FAILED", start: re(`^\s*([^>\s].*? > .*?\S) FAILED(?:\s+\d+\s?ms)?$`), end: re(`^\S|^\s+\S.* (?:STARTED|PASSED|SKIPPED)\b`), test: true},
	// pytest: one block per failure, then a summary with the full names.
	{hint: "___", start: re(`^_{3,} (ERROR collecting .+?) _{3,}$`), end: re(`^_{3,} .* _{3,}$|^={3,}`), keep: re(`^E  |^\S+:\d+: `)},
	{hint: "___", start: re(`^_{3,} (?:ERROR at (?:setup|teardown) of )?(.+?) _{3,}$`), end: re(`^_{3,} .* _{3,}$|^={3,}`), keep: re(`^[>E]  |^\S+:\d+: `), test: true},
	{hint: ".py", start: re(`^(?:FAILED|ERROR) (\S+\.py::[^\[\s]+(?:\[.*?\])?)(?: - .*)?$`), test: true},
	{hint: ".py", start: re(`^(ERROR \S+\.py)(?: - .*)?$`)},
	// Python's unittest.
	{hint: ": ", start: re(`^(?:FAIL|ERROR): (\S+ \(.+)$`), end: re(`^[=-]{50,}$`), test: true, tail: true, under: true},
	// Jest.
	{hint: "● ", start: re(`^\s+● (.+)$`), end: re(`^(?:Test Suites:|FAIL |PASS |Summary of all)`), test: true},
	// Vitest. A suite that couldn't be loaded has no " > ".
	{hint: "FAIL  ", start: re(`^\s*FAIL  +(?:\|.+?\| )?(\S.* > .*)$`), end: re(`^⎯{3,}|^\s*Test Files\s+\d`), test: true},
	{hint: "FAIL  ", start: re(`^\s*FAIL  +(?:\|.+?\| )?(\S+)(?: \[ .* \])?$`), end: re(`^⎯{3,}|^\s*Test Files\s+\d`)},
	// Cargo, and cargo nextest.
	{hint: "---- ", start: re(`^---- (.+?) (?:stdout|stderr) ----$`), end: re(`^(?:failures:|test result:)`), test: true, noisy: true},
	{hint: "... FAILED", start: re(`^test (.+?) \.\.\. FAILED$`), test: true},
	{hint: "FAIL [", start: re(`^\s+FAIL \[\s*[\d.]+s\] (?:\(.*?\) )?(.+)$`), test: true},
	// Go.
	{hint: "--- FAIL: ", start: re(`^\s*--- FAIL: (\S+) \(`), end: re(`^\s*--- |^(?:FAIL|ok|PASS|panic:|exit status)\b|^=== `), test: true, noisy: true},
	{hint: ".go:", start: re(`^((?:vet: )?[\w./\\-]+\.go:\d+:\d+: .+)$`)},
	// dotnet test.
	{hint: "Failed ", start: re(`^\s*Failed (\S.*) \[[^\]]*\d ?(?:ms|s|m|h)[^\]]*\]$`), end: re(`^\s*(?:Passed|Skipped) \S|^(?:Failed!|Passed!|Results File|Total tests|Test Run)|^\[xUnit`), test: true},
	{hint: "[FAIL]", start: re(`^\[xUnit\.net [\d:.]+\]\s+(.+?) \[FAIL\]$`), test: true},
	// GoogleTest.
	{hint: "[  FAILED  ] ", start: re(`^\[  FAILED  \] ([^\s,]+\.[^\s,]+)(?:, where .*?)?(?: \(\d+ ms\))?$`), test: true, noisy: true},
	// CTest.
	{hint: "***", start: re(`^\s*\d+/\d+ Test\s+#\d+: (.+?) \.{2,}[^*]*\*\*\*(?:Failed|Exception|Timeout|Not Run)`), end: re(`^\s+Start\s+\d+: |^\s*\d+/\d+ Test\s|^\d+% tests passed`), test: true, noisy: true},
	{hint: " - ", start: re(`^\t\s*\d+ - (\S+) \((?:Failed|SEGFAULT|Timeout|Not Run|Subprocess|ILLEGAL|NUMERICAL|OTHER)`), test: true},
	// The Test Anything Protocol, such as node --test.
	{hint: "not ok ", start: re(`^\s*not ok \d+ - (.+?)$`), end: re(`^\s*\.\.\.$|^\s*(?:not )?ok \d`), keep: re(`^\s*(?:error|expected|actual|location|failureType|message|at):`), test: true},

	// Compilers and linters.
	{hint: "error", start: re(`^(error(?:\[E\d+\])?: .+)$`), end: re(`^\s*$`)},                                                         // rustc
	{hint: "e: ", start: re(`^e: (.+)$`)},                                                                                              // kotlinc
	{hint: "error", start: re(`^\s*((?:\S.*)?\S:\d+(?::\d+)?: (?:fatal )?error: .+)$`), end: re(`^\s*$|^\s*\d+ errors?$`), code: true}, // javac, gcc, clang
	{hint: "error", start: re(`^\s*(\S.*\(\d+(?:,\d+)*\)\s?: (?:fatal )?error(?: \w+)?\s?: .+?)(?: \[[^\]]+proj\])?$`)},                // msbuild, tsc, MSVC
	{hint: "error", start: re(`^\s*(\S+\s?: (?:fatal )?error (?:LNK|MSB|CS|NU|NETSDK|C)\d+\s?: .+?)(?: \[[^\]]+proj\])?$`)},            // msbuild without a line
	{hint: "- error", start: re(`^(\S+:\d+:\d+ - error .+)$`), end: re(`^\S`)},                                                         // tsc for people
	{hint: " error ", start: re(`^\s+(\d+:\d+\s+error\s+.+)$`)},                                                                        // eslint
	{hint: "CMake Error", start: re(`^(CMake Error.*)$`), end: re(`^\S`)},                                                              //
	{hint: "SCRIPT ERROR: ", start: re(`^(?:USER )?(SCRIPT ERROR: .+)$`), end: re(`^\S|^\s+GDScript backtrace|^\s+\S+ > .* FAILED`)},   // Godot

	// General signs of trouble, for output nothing above knows.
	{hint: "Traceback", start: re(`^(Traceback \(most recent call last\):)$`), end: re(`^\S`), tail: true, last: true, weak: true},
	{hint: ": ", start: re(`^((?:panic|fatal error|fatal|Unhandled exception)(?: at .*)?: .+)$`), end: re(`^\s*$`), weak: true},
	{hint: "Exception in thread", start: re(`^(Exception in thread .+)$`), end: re(`^\S`), weak: true},
	{hint: "FAIL", start: re(`^\s*(?:\[\s*FAIL(?:ED)?\s*\]:?|FAIL(?:ED)?:?)\s+(\S.*)$`), end: re(`^\S|^\s*$`), test: true, weak: true},
	{hint: "FAIL", start: re(`^\s*(\S.*?)(?:\s*\.{2,}|:| -)?\s+FAIL(?:ED)?$`), end: re(`^\S|^\s*$`), test: true, weak: true},
	{start: re(`^\s*[✗✘✖❌]\s+(\S.*)$`), end: re(`^\S|^\s*$`), test: true, weak: true, hint: "\xe2"},
}

var (
	ansi     = re(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][A-Z0-9]`)
	dashes   = re(`^[-=]{20,}$`)
	took     = re(`\s*[\[(]?\s*(?:<\s*)?\d+(?:[.,]\d+)?\s*(?:ms|s|sec|m|min)\s*[\])]?$`)
	jestFile = re(`^FAIL\s+(?:\S+\s+)?(\S+\.\w+)`)
	// Go and GoogleTest print a test's messages before they say it failed.
	started   = re(`^(?:=== (?:RUN|CONT|NAME)\s+|\[ RUN      \] )(\S+)`)
	goPackage = re(`^FAIL\t(\S+)\t`)
	// pnpm, turbo and docker put the package in front of every line.
	prefix = re(`^(?:[\w@./-]+ [\w:-]+: |[\w@./-]+:[\w:-]+: |#\d+ [\d.]+ )`)
	// Lines that count failures or name a build step, not a test.
	notNames = re(`(?i)^(?:>|\(|\d+$|\d+ |build\b|test session|tests?\b.*\b(?:run|failed)|errors?=|failures?=)|\b(?:tests?|suites?|checks?)$|\t|^[,:]`)
	// Cargo repeats what was already said, and jest shows the console this way.
	repeats = re(`^error: (?:could not compile|test failed|aborting due|\d+ targets? failed|build failed)|^Console$`)
	// The line that says what went wrong, in a long detail.
	focus = re(`(?i)\b(?:assert\w*|expected|error|exception|fail(?:ed|ure))\b|_test\.go:\d+: `)
	// Frames inside test libraries and runtimes.
	frames = re(`^\s*at (?:app//|java\.base/|platform//)?(?:org\.junit|junit\.|org\.opentest4j|org\.assertj|org\.hamcrest|org\.gradle|java\.|jdk\.|sun\.|kotlin\.|System\.|Xunit\.|NUnit\.|Microsoft\.)|^\s*at .*(?:[\\/]node_modules[\\/]|\(?node:internal)|^\s*\[\d+\] .*addons/gdUnit4`)
)

func lines(text string) []string {
	out := strings.Split(strings.TrimRight(text, "\r\n \t"), "\n")
	for i, l := range out {
		l = strings.TrimRight(l, "\r")
		if strings.IndexByte(l, 0x1b) >= 0 {
			l = ansi.ReplaceAllString(l, "")
		}
		// A progress bar rewrites its line; only the last state counts.
		if j := strings.LastIndexByte(l, '\r'); j >= 0 {
			l = l[j+1:]
		}
		out[i] = strings.TrimRight(l, " \t\r")
	}
	return out
}

// match finds the rule for line i, and the name in it.
func match(ls []string, i int) (*rule, string) {
	line := ls[i]
	if len(line) > 4000 {
		return nil, ""
	}
	for k := range rules {
		r := &rules[k]
		if !strings.Contains(line, r.hint) || r.under && (i+1 >= len(ls) || !dashes.MatchString(ls[i+1])) {
			continue
		}
		if m := r.start.FindStringSubmatch(line); m != nil {
			return r, m[1]
		}
	}
	return nil, ""
}

// Parse finds the failures in the output of any of the tools it knows.
func Parse(text string) []Failure { return parse(lines(text)) }

func parse(ls []string) []Failure {
	found := scan(ls)
	for _, f := range found {
		if !f.Weak {
			return found
		}
	}
	// Perhaps every line starts with the package it comes from.
	cut, n := make([]string, len(ls)), 0
	for i, l := range ls {
		if m := prefix.FindString(l); m != "" {
			l, n = l[len(m):], n+1
		}
		cut[i] = l
	}
	if n > 0 {
		for _, f := range scan(cut) {
			if !f.Weak {
				return scan(cut)
			}
		}
	}
	return found
}

func scan(ls []string) []Failure {
	var found []Failure
	file, head := "", "" // the file jest reports on, and the last line that wasn't indented
	said, test := map[string][]string{}, ""
	unnamed := 0 // Go tests from here on don't have their package yet
	for i := 0; i < len(ls); {
		l := ls[i]
		if m := jestFile.FindStringSubmatch(l); m != nil {
			file = m[1]
		}
		if m := goPackage.FindStringSubmatch(l); m != nil {
			for ; unnamed < len(found); unnamed++ {
				if found[unnamed].golang {
					found[unnamed].Name = m[1] + ": " + found[unnamed].Name
				}
			}
		}
		r, name := match(ls, i)
		if r == nil {
			if m := started.FindStringSubmatch(l); m != nil {
				if test = m[1]; strings.Contains(l, " RUN ") {
					delete(said, test)
				}
			} else if test != "" {
				if said[test] = append(said[test], l); len(said[test]) > 400 {
					said[test] = said[test][200:]
				}
			}
			if l != "" && l[0] != ' ' && l[0] != '\t' {
				head = l
			}
			i++
			continue
		}
		test = ""
		f := Failure{Name: name, Test: r.test, Weak: r.weak, golang: r.hint == "--- FAIL: "}
		j := i + 1
		if r.end != nil {
			if j < len(ls) && dashes.MatchString(ls[j]) {
				j++
			}
			from := j
			for j < len(ls) && !r.end.MatchString(ls[j]) {
				if r.code && ls[j] == strings.TrimLeft(ls[j], " \t") && (j+1 >= len(ls) || strings.TrimSpace(ls[j+1]) != "^") {
					break
				}
				if n, _ := match(ls, j); n != nil && !n.weak && (n.test || !r.test) {
					break
				}
				j++
			}
			if r.last && j < len(ls) {
				j++
			}
			seen := 0
			if f.Detail, seen = detail(ls[from:j], r); len(f.Detail) > 0 {
				f.end = from + seen
			}
		}
		if before := said[name]; len(f.Detail) == 0 && len(before) > 0 && r.test {
			f.Detail, _ = detail(before, r)
			f.end = i + 1
			delete(said, name)
		}
		switch {
		case r.hint == "● ":
			if name == "Test suite failed to run" {
				f.Name, f.Test = file+": "+name, false
			} else if file != "" {
				f.Name = file + " › " + name
			}
		case r.hint == " error " && head != "":
			f.Name = head + ":" + strings.Join(strings.Fields(name), " ")
		case r.hint == "Traceback" && len(f.Detail) > 0:
			last := len(f.Detail) - 1
			f.Name, f.Detail = f.Detail[last], f.Detail[max(0, last-4):last]
		case r.hint == "not ok ":
			d := strings.Join(f.Detail, "\n")
			if strings.Contains(name, "# SKIP") || strings.Contains(name, "# TODO") || strings.Contains(d, "subtestsFailed") {
				i = j
				continue
			}
		}
		if r.weak && r.test {
			f.Name = took.ReplaceAllString(f.Name, "")
		}
		if f.Name != "" && !repeats.MatchString(name) && !(r.weak && (notNames.MatchString(f.Name) || notNames.MatchString(name))) {
			found = append(found, f)
		}
		i = j
	}
	return tidy(found)
}

// detail picks the lines worth showing, and says how many lines it covered.
func detail(ls []string, r *rule) ([]string, int) {
	var out []string
	var at []int
	pick := func(only *regexp.Regexp) {
		for i, l := range ls {
			if strings.TrimSpace(l) != "" && !frames.MatchString(l) && (only == nil || only.MatchString(l)) {
				out, at = append(out, l), append(at, i+1)
			}
		}
	}
	pick(r.keep)
	if len(out) == 0 && r.keep != nil {
		pick(nil)
	}
	if len(out) == 0 {
		return nil, 0
	}
	if n := len(out); n > maxDetail {
		cut := func(from, to int) { out, at = out[from:to], at[from:to] }
		first, last, panicked := -1, 0, -1
		for i, l := range out {
			if strings.Contains(l, "panicked at ") && panicked < 0 {
				panicked = i
			}
			if focus.MatchString(l) {
				if last = i; first < 0 {
					first = i
				}
			}
		}
		const half = maxDetail / 2
		switch {
		case r.noisy && panicked >= 0:
			cut(panicked, min(n, panicked+maxDetail))
		case r.tail || r.noisy && first < 0:
			cut(n-maxDetail, n)
		case r.noisy && n-first > maxDetail:
			// What went wrong is near the first line that sounds like it, or near
			// the last, so show both.
			a, b := max(0, first-1), min(n-half, max(first-1+half, last-half+2))
			at = append(at[a:a+half:a+half], at[b:b+half]...)
			out = append(append(out[a:a+half:a+half], "…"), out[b:b+half]...)
		case r.noisy:
			cut(n-maxDetail, n)
		default:
			cut(0, maxDetail)
		}
	}
	return dedent(out), at[len(at)-1]
}

// dedent removes the indentation that all lines share.
func dedent(ls []string) []string {
	same := ""
	for i, l := range ls {
		in := l[:len(l)-len(strings.TrimLeft(l, " \t"))]
		if i == 0 {
			same = in
		}
		for !strings.HasPrefix(in, same) {
			same = same[:len(same)-1]
		}
	}
	out := make([]string, len(ls))
	for i := range ls {
		out[i] = ls[i][len(same):]
	}
	return out
}

// tidy joins what a log says twice about the same failure.
func tidy(in []Failure) []Failure {
	// Pytest's summary has the full names of the blocks above it, in the same
	// order.
	full := map[string][]string{}
	for _, f := range in {
		if p, n, ok := strings.Cut(f.Name, ".py::"); ok && f.Test {
			short := strings.ReplaceAll(n, "::", ".")
			full[short] = append(full[short], p+".py::"+n)
		}
	}
	var order []Failure
	type key struct{ name, start string }
	exact, bare, first := map[key]int{}, map[string]int{}, map[string]int{}
	parents := map[string]bool{} // files, suites and tests that a sure name is part of
	for _, f := range in {
		if names := full[f.Name]; len(names) > 0 {
			pick := 0
			for i, n := range names {
				path, _, _ := strings.Cut(n, "::")
				if len(f.Detail) > 0 && strings.Contains("\n"+strings.Join(f.Detail, "\n"), "\n"+path+":") {
					pick = i
					break
				}
			}
			short := f.Name
			f.Name = names[pick]
			full[short] = append(names[:pick:pick], names[pick+1:]...)
		}
		if n, ok := strings.CutPrefix(f.Name, "ERROR collecting "); ok {
			f.Name = "ERROR " + n
		}
		f.Name = strings.TrimPrefix(f.Name, "vet: ")
		// Two failures can have the same name, so the detail counts too, unless
		// one of them has none.
		k := key{f.Name, strings.Join(strings.Fields(strings.Join(f.Detail[:min(4, len(f.Detail))], " ")), " ")}
		i, dup := exact[k]
		if !dup && len(f.Detail) == 0 {
			i, dup = first[f.Name]
		}
		if !dup && len(f.Detail) > 0 {
			if i, dup = bare[f.Name]; dup {
				order[i].Detail, order[i].end = f.Detail, f.end
				exact[k] = i
				delete(bare, f.Name)
			}
		}
		if dup {
			continue
		}
		exact[k] = len(order)
		if _, ok := first[f.Name]; !ok {
			first[f.Name] = len(order)
		}
		if len(f.Detail) == 0 {
			bare[f.Name] = len(order)
		}
		order = append(order, f)
		if !f.Weak {
			for _, sep := range []string{" > ", " › ", "::", ": ", "/"} {
				for at := strings.Index(f.Name, sep); at > 0; {
					parents[f.Name[:at]] = true
					next := strings.Index(f.Name[at+len(sep):], sep)
					if next < 0 {
						break
					}
					at += len(sep) + next
				}
			}
		}
	}
	out := order[:0]
	for _, f := range order {
		// A file whose tests are named already, or a Go test whose failure is in
		// a part of it.
		if parents[f.Name] && (f.Weak || f.golang && len(f.Detail) == 0) {
			continue
		}
		out = append(out, f)
	}
	return out
}

// Tests returns the names of the failed tests, without build errors. Guesses
// are only used when nothing better was found.
func Tests(all []Failure) []string {
	var sure, guess []string
	seen := map[string]bool{}
	for _, f := range all {
		if !f.Test || seen[f.Name] {
			continue
		}
		seen[f.Name] = true
		if f.Weak {
			guess = append(guess, f.Name)
		} else {
			sure = append(sure, f.Name)
		}
	}
	if len(sure) > 0 {
		return sure
	}
	return guess
}

// Sure reports whether a log names a failed test in a form that only a test
// tool prints.
func Sure(all []Failure) bool {
	for _, f := range all {
		if f.Test && !f.Weak {
			return true
		}
	}
	return false
}

// Short reports whether a log is small enough to show as it is.
func Short(text string) bool {
	return len(text) <= shortBytes && strings.Count(text, "\n") <= shortLines
}

// Render shortens the log of a failed job. command prints the whole log. With
// end it also shows the last lines; without, it is for someone who has just
// seen the output go by. The answer is false when cutting isn't worth it.
func Render(text, command string, end bool) (string, bool) {
	if end && Short(text) {
		return "", false
	}
	ls := lines(text)
	found := parse(ls)
	var tests, errors, guesses []Failure
	for _, f := range found {
		switch {
		case f.Weak:
			guesses = append(guesses, f)
		case f.Test:
			tests = append(tests, f)
		default:
			errors = append(errors, f)
		}
	}
	if len(tests)+len(errors) == 0 {
		tests, guesses = guesses, nil
	}
	b := &builder{}
	last := 0
	section := func(fs []Failure, one, many string, limit int) {
		if len(fs) == 0 {
			return
		}
		if len(fs) == 1 {
			b.add(one)
		} else {
			b.add(fmt.Sprintf(many, len(fs)))
		}
		b.add("")
		shown := 0
		for _, f := range fs {
			if shown == limit || b.size > MaxReport/2 {
				break
			}
			b.add(f.Name)
			for _, l := range f.Detail {
				b.add("  " + l)
			}
			b.add("")
			last = max(last, f.end)
			shown++
		}
		if rest := fs[shown:]; len(rest) > 0 {
			if shown > 0 {
				b.add("Also:")
			}
			for i, f := range rest {
				if i == maxNames || b.size > MaxReport*3/4 {
					b.add(fmt.Sprintf("  and %d more", len(rest)-i))
					break
				}
				b.add("  " + f.Name)
			}
			b.add("")
		}
	}
	what := "failure"
	if len(tests) > 0 && tests[0].Test {
		what = "test failure"
	}
	section(tests, "1 "+what+":", "%d "+what+"s:", maxFull)
	section(errors, "1 error:", "%d errors:", maxFull/2)
	section(guesses, "The output also says this failed:", "The output also says these %d failed:", 3)
	if !end {
		if len(found) == 0 {
			return "", false
		}
		return b.String() + "Full log: " + command + "\n", true
	}
	want := 60
	if len(found) > 0 {
		want = 15
	}
	from := max(len(ls)-want, 0)
	if last < len(ls) {
		from = max(from, last)
	}
	b.end(ls[from:])
	text2 := b.String() + "Full log: " + command + "\n"
	return text2, len(text2) <= len(text)*3/4
}

// End shows the last lines of a log in which nothing was recognised.
func End(text, command string) string {
	ls := lines(text)
	b := &builder{}
	b.end(ls[max(0, len(ls)-30):])
	return b.String() + "Full log: " + command + "\n"
}

// SameEnd reports whether part has the last line of all.
func SameEnd(part, all string) bool {
	ls := lines(all)
	return strings.Contains(strings.Join(lines(part), "\n"), ls[len(ls)-1])
}

type builder struct {
	strings.Builder
	size int
}

func (b *builder) add(l string) {
	l = clip(l)
	b.WriteString(l + "\n")
	b.size += len(l) + 1
}

// end adds as many of the last lines as fit.
func (b *builder) end(ls []string) {
	var keep []string
	blank := true
	for _, l := range ls {
		if l = clip(l); l == "" && blank {
			continue
		}
		blank = l == ""
		keep = append(keep, l)
	}
	size := 0
	for i := len(keep) - 1; i >= 0; i-- {
		if size += len(keep[i]) + 1; b.size+size > MaxReport-600 {
			keep = keep[i+1:]
			break
		}
	}
	if len(keep) == 0 {
		return
	}
	b.add("The end of the log:")
	b.add("")
	for _, l := range keep {
		b.add(l)
	}
	b.add("")
}

func clip(l string) string {
	if len(l) <= maxClip {
		return l
	}
	n := maxClip
	for n > 0 && !utf8.RuneStart(l[n]) {
		n--
	}
	return l[:n] + "…"
}

// Shows reports whether part already has every failure that is in all, with
// the start of its detail.
func Shows(part, all string) bool {
	for _, f := range Parse(all) {
		if !strings.Contains(part, f.Name[strings.LastIndexAny(f.Name, ">:›")+1:]) || len(f.Detail) > 0 && !strings.Contains(part, f.Detail[0]) {
			return false
		}
	}
	return true
}
