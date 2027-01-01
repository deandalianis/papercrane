package rules

import (
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	set, err := Compile(nil, []string{`^npm run test:unit-fast`})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ shell, cmd, rule, prefix string }{
		{"bash", "./gradlew build", "gradle", ""},
		{"powershell", `.\gradlew.bat test --info`, "gradle", ""},
		{"powershell", `& "C:\My Tools\gradlew.bat" build`, "gradle", ""},
		{"bash", "gradlew --version", "", ""},
		{"bash", "gradle bootRun", "", ""},
		{"bash", "cd web && npm ci && npm run build", "node-build", "cd web &&"},
		{"bash", "cd web || exit 1; npm test", "node-build", ""},
		{"powershell", `$env:CI="1"; cd web; npm test`, "node-build", `$env:CI="1"; cd web;`},
		{"bash", "npm --prefix apps/web run build 2>&1 | tail -40", "node-build", ""},
		{"bash", "pnpm --filter web test", "node-build", ""},
		{"bash", "pnpm -r build", "node-build", ""},
		{"bash", "npm run dev", "", ""},
		{"bash", "npm run build && npm start", "", ""},
		{"bash", "npx vitest --watch", "", ""},
		{"bash", "npx vitest run", "node-build", ""},
		{"bash", "npm test -- --watchAll=false", "node-build", ""},
		{"bash", "npm run test:unit-fast", "", ""},
		{"bash", "npx playwright test", "browser-tests", ""},
		{"bash", "CI=1 timeout 300 mvn -q verify", "maven", ""},
		{"bash", "docker compose -f a.yml build", "docker", ""},
		{"bash", "docker compose up -d --build", "docker", ""},
		{"bash", "docker compose up --build", "", ""},
		{"bash", "docker ps", "", ""},
		{"bash", "docker builder prune", "", ""},
		{"bash", `"/c/Godot/Godot_v4.5-stable_win64_console.exe" --headless --path . --export-release Win`, "godot", ""},
		{"bash", "cargo +nightly test", "cargo", ""},
		{"bash", "cargo --version", "", ""},
		{"bash", "dotnet build -c Release", "dotnet", ""},
		{"bash", "go test ./...", "go", ""},
		{"bash", "python -m pytest -x", "python-tests", ""},
		{"bash", `bash -c "cd x && npm run build"`, "node-build", ""},
		{"bash", `powershell -NoProfile -Command "./gradlew build"`, "gradle", ""},
		{"bash", `cmd /c "gradlew.bat build"`, "gradle", ""},
		{"bash", `git commit -m "npm run build; npm test"`, "", ""},
		{"bash", "cat <<'EOF' > notes.md\nnpm run build\nEOF\nls", "", ""},
		{"bash", "echo hi # npm run build", "", ""},
		{"bash", "npm run build &", "", ""},
		{"bash", "npm run build > out.txt 2>&1", "node-build", ""},
		{"bash", "grep -r 'npm run build' .", "", ""},
		{"bash", "git status; ls", "", ""},
		{"bash", "(cd a && npm test)", "node-build", ""},
	}
	for _, c := range cases {
		r := set.Classify(c.cmd, c.shell)
		if r.Rule != c.rule || r.Heavy != (c.rule != "") {
			t.Errorf("%q: got rule %q (%s), want %q", c.cmd, r.Rule, r.Reason, c.rule)
		}
		if r.Heavy && r.Prefix != c.prefix {
			t.Errorf("%q: got prefix %q, want %q", c.cmd, r.Prefix, c.prefix)
		}
	}
}

func TestLargestPartSetsCost(t *testing.T) {
	set, _ := Compile(nil, nil)
	r := set.Classify("npm ci && cargo build", "bash")
	if r.CPU != 6 || r.RAMGB != 4 || r.Rule != "cargo" {
		t.Fatalf("got %+v", r)
	}
}

func TestCustomRuleReplacesDefault(t *testing.T) {
	set, err := Compile([]Rule{{Name: "gradle", Match: `^gradlew`, CPU: 1, RAMGB: 1}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r := set.Classify("gradlew build", "bash"); r.CPU != 1 {
		t.Fatalf("got %+v", r)
	}
	if _, err := Compile([]Rule{{Name: "x", Match: "(", CPU: 1, RAMGB: 1}}, nil); err == nil {
		t.Fatal("a broken pattern must be reported")
	}
}

func TestOnlyChecksAreReused(t *testing.T) {
	set, err := Compile([]Rule{{Name: "mine", Match: "^verify-all", CPU: 1, RAMGB: 1, Reuse: true}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for cmd, want := range map[string]bool{
		"npm test": true, "npm run lint && npm run typecheck": true, "npm test 2>&1 | tail -20": true,
		"cd web && npm run test:unit": true, "./gradlew test --tests com.x.FooTest": true, "./gradlew :api:check": true,
		"npx vitest run src/a.test.ts": true, "npx tsc --noEmit": true, "go test ./...": true, "verify-all": true,
		"npm run build": false, "npm ci && npm test": false, "./gradlew clean test": false, "./gradlew build": false,
		"npm run test:e2e": false, "npm test -- -u": false, "npm run lint -- --fix": false, "npm test > out.txt": false,
		"npm test; echo done": false, "npm test | tee log": false, "go test -count=1 ./...": false, "npx tsc": false,
		"npm run test:integration": false, "npm test || true": false, "mvn verify": false,
	} {
		if r := set.Classify(cmd, "bash"); r.Reuse != want || !r.Heavy {
			t.Errorf("%q: reuse %v (heavy %v), want %v", cmd, r.Reuse, r.Heavy, want)
		}
	}
}

// Every test is watched for flakiness, also those that always run again.
func TestChecksAreNamed(t *testing.T) {
	set, _ := Compile(nil, nil)
	set.AddTestCommand("python tools/run_tests.py")
	for cmd, want := range map[string]string{
		"python tools/run_tests.py":                           "python tools/run_tests.py",
		"python tools/run_tests.py a_test.gd 2>&1 | tail -30": "python tools/run_tests.py a_test.gd",
		"npm test":                    "npm test",
		"CI=1  npm test | grep -v ok": "CI=1 npm test",
		"npm run lint && npm test 2>&1 | tail -20": "npm run lint && npm test",
		"npm run test:e2e":                         "npm run test:e2e",
		"npx playwright test":                      "npx playwright test",
		"cd web && npm test":                       "npm test",
		"npm run build":                            "",
		"npm ci && npm test":                       "",
		"npm test; echo done":                      "",
		"npm test > out.txt":                       "",
		"npm test | tee log | tail -5":             "npm test",
		"ctest --test-dir build":                   "ctest --test-dir build",
		"make -j4 test":                            "make -j4 test",
		"make all":                                 "",
		"godot --headless -s res://addons/gdUnit4/bin/GdUnitCmdTool.gd -a test": "godot --headless -s res://addons/gdUnit4/bin/GdUnitCmdTool.gd -a test",
		// A pipe hides how the first check ended.
		"npm run lint | tail -1 && npm test":               "",
		"(npm test | tail -5)":                             "",
		"(npm run lint && npm test | tail -5)":             "",
		"{ npm test | tail -5; }":                          "",
		"! npm test":                                       "",
		"(! npm test)":                                     "",
		"(!(npm test))":                                    "",
		`(npm test -- "$DIR" | grep "failed")`:             "",
		`(npm test -- "a \"b" | grep "failed")`:            "",
		`npm test -- "$A" && (npm test -- "$B" | tail -5)`: "",
		"# Don't hide it\n(npm test | grep 'failed')":      "",
		`(npm test -- a\) | tail -5)`:                      "",
		"(npx eslint *.{ts,tsx} | tail -5)":                "",
		"((npm test) | tail -5)":                           "",
		"npx eslint src/*.{ts,tsx} && (npm test | tail)":   "",
		"npx eslint ${DIR} && (npm test | tail -5)":        "",
		"time (npm test | tail -5)":                        "",
		"(time !(npm test))":                               "",
		`(npm test -- $'it\\'s' | tail -5)`:                "",
		// These hide nothing, but telling them apart isn't worth the risk.
		"(npm test) | tail -5":                      "",
		"(npm run lint && npm test) 2>&1 | tail -5": "",
		// Brackets that hide nothing.
		"(npm test)":                                      "(npm test)",
		`go test -run "^(TestA|TestB)$" ./...`:            `go test -run "^(TestA|TestB)$" ./...`,
		"npx eslint src/**/*.{ts,tsx} | tail -20":         "npx eslint src/**/*.{ts,tsx}",
		`pytest "${DIR}/unit" | tail -20`:                 `pytest "${DIR}/unit"`,
		`npm test | grep -E "(fail|pass)$"`:               "npm test",
		"npm test -- -t 'adds (a) | b!' | tail -5":        "npm test -- -t 'adds (a) | b!'",
		"python - <<'E'\nx\nE\npython tools/run_tests.py": "",
	} {
		r := set.Classify(cmd, "bash")
		if r.Check != want {
			t.Errorf("%q: got %q, want %q", cmd, r.Check, want)
		}
		if r.Rule == "project-tests" && r.Reuse {
			t.Errorf("%q must always run", cmd)
		}
	}
	for cmd, early := range map[string]bool{"npm test | head -5": true, "npm test | grep -q ok": true, "npm test | tail -5": false, "npm test": false,
		"npm run build | head": true, "npm test | ./own": false} {
		if r := set.Classify(cmd, "bash"); r.Early != early || r.Rule == "" {
			t.Errorf("%q: got early %v", cmd, r.Early)
		}
	}
	// PowerShell ends the first command early, and gives the exit code of the last
	// program, so these say nothing about the tests.
	for _, cmd := range []string{"npm test | Select-Object -First 5", "npm test | tail -5", "npm test | grep ok", "(npm test | Select-Object -Last 5)", "(npm test) -and (npm run lint)"} {
		if r := set.Classify(cmd, "powershell"); r.Reuse || r.Check != "" {
			t.Errorf("%q: got %+v", cmd, r)
		}
	}
	for _, cmd := range []string{"npm test", "npm test | Select-Object -Last 5", "npm test 2>&1 | Select-String fail"} {
		if r := set.Classify(cmd, "powershell"); !r.Reuse || r.Check != "npm test" {
			t.Errorf("%q: got %+v", cmd, r)
		}
	}
}

func TestProjectTestCommand(t *testing.T) {
	set, _ := Compile(nil, nil)
	if err := set.AddTestCommand("python tools/run_tests.py --walks-if-affected"); err != nil {
		t.Fatal(err)
	}
	for cmd, want := range map[string]string{
		"python tools/run_tests.py":                                "project-tests",
		"python tools/run_tests.py --train 2>&1 | tail -30":        "project-tests",
		"cd ../shop-12 && python tools/run_tests.py a_test.gd":     "project-tests",
		`python "D:/My Code/shop/tools/run_tests.py" --level unit`: "project-tests",
		"py -3 tools\\run_tests.py":                                "project-tests",
		"PYTHONUTF8=1 python -u ./tools/run_tests.py":              "project-tests",
		"python tools/run_tests.py --list":                         "",
		"python tools/run_tests.py --help":                         "",
		"python tools/check.py":                                    "",
		"python tools/not_run_tests.py":                            "",
		"cat tools/run_tests.py":                                   "",
		"git add tools/run_tests.py":                               "",
		"npm test":                                                 "node-build",
	} {
		r := set.Classify(cmd, "bash")
		if r.Rule != want || r.Reuse && want == "project-tests" {
			t.Errorf("%q: got %+v, want %q", cmd, r, want)
		}
	}
	set, _ = Compile(nil, nil)
	set.AddTestCommand("node scripts/run-tests.mjs")
	if r := set.Classify("node scripts/run-tests.mjs", "bash"); r.Limit != 180 {
		t.Errorf("got %+v", r)
	}
	set, _ = Compile(nil, nil)
	set.AddTestCommand("npm test")
	if r := set.Classify("npm test", "bash"); r.Rule != "node-build" || !r.Reuse {
		t.Errorf("a known command must keep its own rule: %+v", r)
	}
}

// The full output is copied where a pipe would shorten it.
func TestTaps(t *testing.T) {
	set, _ := Compile(nil, nil)
	for _, c := range []struct {
		shell, cmd, want string // | marks each tap
		last             bool
	}{
		{"bash", "npm test 2>&1 | tail -20", "npm test 2>&1 |# tail -20", true},
		{"bash", "npm test |& tail -20", "npm test |&# tail -20", true},
		{"bash", "rm -rf out; npm test | grep -E 'fail|pass' | tail -5", "rm -rf out; npm test |# grep -E 'fail|pass' | tail -5", true},
		{"bash", "npm run lint | tail -5 && npm test | tail -9", "npm run lint |# tail -5 && npm test |# tail -9", true},
		{"bash", "npm test | tail -5; echo done", "npm test |# tail -5; echo done", false},
		{"bash", "npm test", "npm test", false},
		{"bash", "npm test && git log | tail -5", "npm test && git log | tail -5", false},
		// These stop reading early, so the tool may fail just because of them.
		{"bash", "npm test | head -20", "npm test | head -20", false},
		{"bash", "npm test | grep -q ok", "npm test | grep -q ok", false},
		{"bash", "npm test | grep -m1 ok", "npm test | grep -m1 ok", false},
		{"bash", "npm test | sed '/x/q'", "npm test | sed '/x/q'", false},
		{"bash", `npm test | grep -E "a\.b|c/d"`, `npm test |# grep -E "a\.b|c/d"`, true},
		{"bash", "npm test | ./own-tool", "npm test | ./own-tool", false},
		// A copy would move the places these look at.
		{"bash", "npm test | tail -5; echo ${PIPESTATUS[1]}", "npm test | tail -5; echo ${PIPESTATUS[1]}", false},
		{"bash", "npm test | tail -5; echo ${PIPESTATUS[0]}", "npm test |# tail -5; echo ${PIPESTATUS[0]}", false},
		{"bash", "set -x; npm test | tail -5", "set -x; npm test | tail -5", false},
		{"powershell", "npm test 2>&1 | Select-Object -Last 20", "npm test 2>&1 |# Select-Object -Last 20", true},
		{"powershell", "npm test | Select-Object -First 20", "npm test | Select-Object -First 20", false},
		{"powershell", "npm test | sls fail", "npm test |# sls fail", true},
	} {
		r := set.Classify(c.cmd, c.shell)
		got := r.Rest
		for i := len(r.Taps) - 1; i >= 0; i-- {
			got = got[:r.Taps[i]] + "#" + got[r.Taps[i]:]
		}
		if got != c.want || r.Piped != c.last {
			t.Errorf("%q: got %q, last %v", c.cmd, got, r.Piped)
		}
	}
	// Places count from the start of the queued part.
	if r := set.Classify("cd web && npm test | tail -5", "bash"); len(r.Taps) != 1 || r.Rest[:r.Taps[0]] != "npm test |" {
		t.Errorf("got %+v", r)
	}
}

func TestTitlesSayWhatIsBuilt(t *testing.T) {
	set, _ := Compile(nil, nil)
	set.AddTestCommand("python tools/run_tests.py --walks-if-affected")
	for cmd, want := range map[string]string{
		"python - <<'E'\nopen('a').write('npm test')\nE\npython tools/run_tests.py 2>&1 | tail -40": "full tests",
		"python tools/run_tests.py --walks-if-affected":                                             "full tests",
		`python "D:/My Code/shop/tools/run_tests.py" --level unit`:                                  "tests --level unit",
		"cd ../shop-12 && python tools/run_tests.py a_test.gd > o.txt":                              "tests a_test.gd",
		"sed -i 's/a/b/' x.java && ./gradlew.bat :api:test --tests com.x.FooTest":                   "gradlew :api:test --tests com.x.FooTest",
		"npm ci && CI=1 npm run build 2>&1 | tail -5":                                               "npm ci, npm run build",
		"npm test; npm test":                                           "npm test",
		`npx vitest run -t "cart > adds" 2>&1 | tail -5`:               `vitest run -t "cart > adds"`,
		`bash -c "cd x && npm run build"`:                              "npm run build",
		"cargo build " + strings.Repeat("--features a-long-name ", 10): "cargo build --features a-long-name --features a-long-name --features a-long-nam…",
	} {
		if r := set.Classify(cmd, "bash"); r.Title != want {
			t.Errorf("%q: got %q, want %q", cmd, r.Title, want)
		}
	}
	set, _ = Compile(nil, nil)
	set.AddTestCommand("python tools/run_tests.py --suite unit --fast")
	for cmd, want := range map[string]string{"python tools/run_tests.py --suite unit --fast": "full tests", "python tools/run_tests.py --fast": "tests --fast"} {
		if r := set.Classify(cmd, "bash"); r.Title != want {
			t.Errorf("%q: got %q, want %q", cmd, r.Title, want)
		}
	}
	set, _ = Compile(nil, nil)
	set.AddTestCommand("npm --prefix web test")
	if r := set.Classify("npm --prefix web test | tail -5", "bash"); r.Title != "full tests" {
		t.Errorf("a test command that needs no rule of its own: got %q", r.Title)
	}
	if r := set.Classify("npm --prefix web test -- a.test.ts", "bash"); r.Title != "npm test -- a.test.ts" {
		t.Errorf("got %q", r.Title)
	}
}

func TestMeasurementsAreQuiet(t *testing.T) {
	set, err := Compile([]Rule{{Name: "frames", Match: `^python tools/perf`, CPU: 1, RAMGB: 1, Quiet: true}}, []string{"^node skipped"})
	if err != nil {
		t.Fatal(err)
	}
	for cmd, want := range map[string]bool{
		"cargo bench": true, "go test -bench=. ./...": true, "go test ./... -bench . -run x": true, "hyperfine 'a' 'b'": true,
		"go build ./... && go test -bench . ./x": true, "python tools/perf_scene.py --flood": true,
		"cargo bench --no-run": false, "go test ./bench": false, "npm run test -- perf": false, "cargo test": false,
	} {
		if r := set.Classify(cmd, "bash"); r.Quiet != want || want && (!r.Heavy || r.Reuse || r.Check != "" || r.Share) {
			t.Errorf("%s: got %+v", cmd, r)
		}
	}
	if r := set.Classify("cargo bench --no-run", "bash"); r.Rule != "cargo" {
		t.Errorf("building benchmarks is still a build, got %+v", r)
	}
	if r := set.Measure("cd x && node skipped.js 2>&1", "bash"); !r.Heavy || !r.Quiet || r.Rest != "node skipped.js 2>&1" || r.Title != "node skipped.js" {
		t.Errorf("a marked command must be queued, got %+v", r)
	}
	if r := set.Measure("npm test", "bash"); r.Rule != "node-build" || !r.Quiet || r.Reuse {
		t.Errorf("got %+v", r)
	}
	if r := set.Measure("npm run dev", "bash"); r.Heavy {
		t.Errorf("a server never ends, got %+v", r)
	}
}
