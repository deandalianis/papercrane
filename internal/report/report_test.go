package report

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func sample(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The logs in testdata come from real runs of each tool, except dotnet's and
// own-runner's, which follow the format those tools document.
func TestFindsTheFailuresOfEachTool(t *testing.T) {
	for file, want := range map[string]struct {
		tests  []string
		detail string // of the first failure
	}{
		"gradle":       {[]string{"CartTest > hasName", "CartTest > addsNumbers"}, "java.lang.IllegalStateException at CartTest.java:6"},
		"gradle-full":  {[]string{"CartTest > hasName", "CartTest > addsNumbers"}, "java.lang.RuntimeException: cause"},
		"pytest":       {[]string{"tests/test_cart.py::test_fix", "tests/test_cart.py::test_total", "tests/test_cart.py::TestShop::test_name", "tests/test_cart.py::TestShop::test_param[2]"}, "RuntimeError: fixture broke"},
		"pytest-short": {[]string{"tests/test_cart.py::test_fix", "tests/test_cart.py::test_total", "tests/test_cart.py::TestShop::test_name", "tests/test_cart.py::TestShop::test_param[2]"}, "tests/test_cart.py:14: in broken"},
		"unittest":     {[]string{"test_err (__main__.CartTest.test_err)", "test_sub (__main__.CartTest.test_sub) (i=2)", "test_total (__main__.CartTest.test_total)"}, "ValueError: boom"},
		"npm-jest":     {[]string{"src/cart.test.js › cart › adds numbers", "src/cart.test.js › cart › has a name"}, "Received: 4"},
		"vitest":       {[]string{"src/cart.test.js > cart > adds numbers", "src/cart.test.js > cart > has a name"}, "expected 4 to be 3"},
		"nodetest":     {[]string{"adds numbers"}, "error: '1 == 2'"},
		"cargo":        {[]string{"tests::names", "tests::adds"}, "panicked at src/lib.rs:6:26"},
		"go":           {[]string{"x/a: TestAdd", "x/a: TestSub/one"}, "got 4, want 3"},
		"ctest-out":    {[]string{"adds", "crashes"}, "expected 3, got 4"},
		"dotnet":       {[]string{"Shop.Tests.CartTest.AddsNumbers", `Shop.Tests.CartTest.Prices(name: "tea [hot]", price: 2)`}, "Expected: 3"},
		"gdunit":       {[]string{"res://test/cart_test.gd > test_adds", "res://test/cart_test.gd > test_name"}, "'3'"},
		"own-runner":   {[]string{"test/still_test.gd", "test/economy_test.gd"}, "expected 3, got 4"},
	} {
		got := Parse(sample(t, file))
		if names := Tests(got); !slices.Equal(names, want.tests) {
			t.Errorf("%s: got tests\n  %s\nwant\n  %s", file, strings.Join(names, "\n  "), strings.Join(want.tests, "\n  "))
			continue
		}
		if text := strings.Join(got[0].Detail, "\n"); !strings.Contains(text, want.detail) {
			t.Errorf("%s: the first failure should say %q, got\n%s", file, want.detail, text)
		}
	}
}

func TestFindsBuildErrors(t *testing.T) {
	for file, want := range map[string]struct {
		count int
		text  string
	}{
		"gradle-compile": {2, "Cart.java:1: error: cannot find symbol"},
		"tsc":            {2, "src/a.ts(1,7): error TS2322"},
		"eslint":         {2, "'foo' is not defined"},
		"cargo-build":    {1, "error[E0308]: mismatched types"},
		"go-build":       {1, "b/b.go:2:23: undefined: y"},
		"gcc":            {1, "t.c:4:9: error: 'y' undeclared"},
		"dotnet-build":   {2, "error CS0103"},
		"godot-parse":    {1, `Function "foo_bar()" not found`},
		"pytest-collect": {1, "tests/test_bad.py"},
	} {
		got := Parse(sample(t, file))
		if n := Tests(got); len(n) > 0 {
			t.Errorf("%s: these aren't tests: %q", file, n)
		}
		all := ""
		for _, f := range got {
			all += f.Name + "\n" + strings.Join(f.Detail, "\n") + "\n"
		}
		if len(got) != want.count || !strings.Contains(all, want.text) {
			t.Errorf("%s: want %d errors with %q, got %d:\n%s", file, want.count, want.text, len(got), all)
		}
	}
}

func TestReadsColouredWindowsOutput(t *testing.T) {
	text := "\x1b[31mCartTest > adds() FAILED\x1b[0m\r\n    \x1b[1mjava.lang.AssertionError\x1b[0m\r\n10%\r20%\rdone\r\n"
	got := Parse(text)
	if len(got) != 1 || got[0].Name != "CartTest > adds()" || len(got[0].Detail) != 1 || got[0].Detail[0] != "java.lang.AssertionError" {
		t.Fatalf("got %+v", got)
	}
}

func noise(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "Downloading package number %d of a long list\n", i)
	}
	return b.String()
}

func TestShortLogsAreNeverCut(t *testing.T) {
	if _, cut := Render(noise(100), "log 1", true); cut {
		t.Error("a log of 100 lines was cut")
	}
	// Cutting must be worth it.
	long := strings.Repeat("CartTest > a FAILED\n    x\n", 1) + noise(121)
	if text, cut := Render(long, "log 1", true); cut && len(text) > len(long)*3/4 {
		t.Errorf("the report is nearly as long as the log: %d of %d", len(text), len(long))
	}
}

func TestLongLogsShowWhatMatters(t *testing.T) {
	log := noise(500) + sample(t, "gradle-full") + noise(300) + "The very last line\n"
	text, cut := Render(log, `"C:/x/papercrane.exe" log 12`, true)
	if !cut {
		t.Fatal("not cut")
	}
	for _, want := range []string{"2 test failures", "CartTest > hasName", "wrong total expected:<3> but was:<4>", "The very last line", `"C:/x/papercrane.exe" log 12`} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing from\n%s", want, text)
		}
	}
	if strings.Contains(text, "org.junit.Assert.fail") {
		t.Error("frames of the test library should be left out")
	}
	if n := strings.Count(text, "\n"); n > 60 {
		t.Errorf("%d lines is too long:\n%s", n, text)
	}
}

func TestUnknownOutputShowsTheEnd(t *testing.T) {
	log := noise(1000) + "something odd happened\n"
	text, cut := Render(log, "log 1", true)
	if !cut || !strings.Contains(text, "something odd happened") || !strings.Contains(text, "number 999 of") || strings.Contains(text, "number 5 of") {
		t.Fatalf("got\n%s", text)
	}
}

func TestManyFailuresAreAllNamed(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 45; i++ {
		fmt.Fprintf(&b, "CartTest > case%d FAILED\n%s", i, strings.Repeat("    java.lang.AssertionError: a fairly long message about it\n", 30))
	}
	text, _ := Render(b.String(), "log 1", true)
	for i := 0; i < 45; i++ {
		if !strings.Contains(text, fmt.Sprintf("case%d\n", i)) {
			t.Errorf("case%d isn't named", i)
		}
	}
	if len(text) > MaxReport {
		t.Errorf("the report has %d bytes", len(text))
	}
}

func TestVeryLongLinesAreClipped(t *testing.T) {
	log := noise(300) + "CartTest > a FAILED\n    " + strings.Repeat("x", 100000) + "\n" + strings.Repeat("é", 50000) + "\n"
	text, cut := Render(log, "log 1", true)
	if !cut || len(text) > MaxReport || !strings.Contains(text, "CartTest > a") {
		t.Fatalf("cut %v, %d bytes", cut, len(text))
	}
	if strings.ContainsRune(text, '\uFFFD') {
		t.Error("a character was cut in half")
	}
}

// After live output only the failures are worth repeating.
func TestSummaryAfterLiveOutput(t *testing.T) {
	log := noise(500) + sample(t, "pytest") + noise(300)
	text, _ := Render(log, "log 1", false)
	if !strings.Contains(text, "test_total") || strings.Contains(text, "number 299 of") {
		t.Fatalf("got\n%s", text)
	}
	if text, _ := Render(noise(1000), "log 1", false); strings.Contains(text, "number 999") {
		t.Errorf("nothing was recognised, so there is nothing to repeat:\n%s", text)
	}
}

func TestPassingWordsAreNotFailures(t *testing.T) {
	for _, line := range []string{
		"BUILD FAILED in 7s", "> Task :test FAILED", "0 tests failed", "Failed: 0, Passed: 9", "FAILED (failures=2)",
		"Tests FAILED", "FAIL\tx/a\t0.002s", "FAIL", "test result: ok. 3 passed; 0 failed", "  1 failed, 1 total", "3 tests completed, 2 failed", "no errors found",
		"src/errors.ts: error handling is tested", "The following tests FAILED:", "FAILED: 2",
	} {
		if got := Parse(line + "\n"); len(got) > 0 {
			t.Errorf("%q was read as a failure: %+v", line, got)
		}
	}
}

// A block that never seems to end must not swallow the end of the log.
func TestTheEndIsAlwaysShown(t *testing.T) {
	log := noise(200) + "---- a::b stdout ----\n" + noise(200) + "error: linking failed\n"
	text, _ := Render(log, "log 1", true)
	if !strings.Contains(text, "a::b") || !strings.Contains(text, "linking failed") {
		t.Fatalf("got\n%s", text)
	}
}

func TestLargeLogsAreReadQuickly(t *testing.T) {
	log := strings.Repeat("2026-12-25 10:00:00 INFO  request - error rate: 0 at src/a.go:12 in 3 ms\n", 110_000)
	start := time.Now()
	Parse(log)
	if d := time.Since(start); d > 30*time.Second {
		t.Fatalf("8 MB took %s", d)
	} else {
		t.Log(d)
	}
}

func one(t *testing.T, all []Failure, name string) Failure {
	t.Helper()
	for _, f := range all {
		if f.Name == name {
			return f
		}
	}
	t.Fatalf("no %q in %+v", name, all)
	return Failure{}
}

func says(f Failure, text string) bool { return strings.Contains(strings.Join(f.Detail, "\n"), text) }

func TestASuiteThatCouldNotStartSaysWhy(t *testing.T) {
	got := Parse("FAIL src/cart.test.js\n  ● Console\n\n    console.log\n\n  ● Test suite failed to run\n\n    Cannot find module './pricing' from 'src/cart.js'\n\nTest Suites: 1 failed\n")
	if len(got) != 1 || got[0].Test || got[0].Name != "src/cart.test.js: Test suite failed to run" || !says(got[0], "Cannot find module './pricing'") {
		t.Fatalf("got %+v", got)
	}
}

func TestSameNameInTwoPlacesIsTwoFailures(t *testing.T) {
	cargo := "test tests::works ... FAILED\n\n---- tests::works stdout ----\nthread 'tests::works' panicked at a/src/lib.rs:5:9:\nfirst\n\nfailures:\n    tests::works\n" +
		"test tests::works ... FAILED\n\n---- tests::works stdout ----\nthread 'tests::works' panicked at b/src/lib.rs:7:9:\nsecond\n\nfailures:\n    tests::works\n"
	if got := Parse(cargo); len(got) != 2 || !says(got[0], "first") || !says(got[1], "second") {
		t.Errorf("cargo: got %+v", got)
	}
	if n := Tests(Parse(cargo)); len(n) != 1 {
		t.Errorf("a name is listed once: %q", n)
	}
	golang := "=== RUN   TestParse\n    a_test.go:5: got 1\n--- FAIL: TestParse (0.00s)\nFAIL\nFAIL\tx/a\t0.002s\n" +
		"=== RUN   TestParse\n=== RUN   TestParse/deep\n    b_test.go:9: got 2\n--- FAIL: TestParse (0.00s)\n    --- FAIL: TestParse/deep (0.00s)\nFAIL\nFAIL\tx/b\t0.002s\n"
	got := Parse(golang)
	if !says(one(t, got, "x/a: TestParse"), "got 1") || !says(one(t, got, "x/b: TestParse/deep"), "got 2") || len(got) != 2 {
		t.Errorf("go: got %+v", got)
	}
}

func TestPytestErrorsStayWithTheirTest(t *testing.T) {
	block := func(file, msg string) string {
		return "_______ test_empty _______\n\n    def test_empty():\n>       assert x\nE       AssertionError: " + msg + "\n\n" + file + ":4: AssertionError\n"
	}
	log := "=========== FAILURES ===========\n" + block("tests/test_cart.py", "cart is wrong") + block("tests/test_user.py", "user is wrong") +
		"=========== short test summary info ===========\nFAILED tests/test_cart.py::test_empty - AssertionError: cart is wrong\nFAILED tests/test_user.py::test_empty - AssertionError: user is wrong\n" +
		"FAILED tests/test_user.py::test_split[a - b] - assert [1] == [2]\n"
	got := Parse(log)
	if len(got) != 3 || !says(one(t, got, "tests/test_cart.py::test_empty"), "cart is wrong") || !says(one(t, got, "tests/test_user.py::test_empty"), "user is wrong") {
		t.Errorf("got %+v", got)
	}
	one(t, got, "tests/test_user.py::test_split[a - b]")
}

func TestLongOutputBeforeTheAssertion(t *testing.T) {
	chatter := strings.Repeat("loading a level\n", 80)
	cargo := "---- a::b stdout ----\n" + chatter + "thread 'a::b' panicked at src/lib.rs:5:9:\nleft: 4\nright: 3\nstack backtrace:\n" + strings.Repeat("   0: std::rt::begin\n", 40) + "\nfailures:\n    a::b\n"
	if f := one(t, Parse(cargo), "a::b"); !says(f, "panicked at") || !says(f, "right: 3") {
		t.Errorf("cargo: got %+v", f)
	}
	rows := strings.Repeat("row 3: expected total loaded, no error\n", 150)
	if f := one(t, Parse("---- a::c stdout ----\n"+rows+"thread 'a::c' panicked at src/lib.rs:9:9:\nleft: 1\n\nfailures:\n    a::c\n"), "a::c"); !says(f, "panicked at") || !says(f, "left: 1") {
		t.Errorf("cargo with misleading output: got %+v", f)
	}
	golang := "=== RUN   TestA\n=== PAUSE TestA\n=== CONT  TestA\n    a_test.go:5: the useful message\n=== CONT  TestB\n    b_test.go:5: b is fine\n=== NAME  TestA\n    a_test.go:9: cleaning up\n--- FAIL: TestA (0.00s)\n" +
		"=== RUN   TestC\n" + chatter + chatter + chatter + chatter + "    c_test.go:7: got 1\n--- FAIL: TestC (0.00s)\nFAIL\nFAIL\tx/a\t0.1s\n"
	got := Parse(golang)
	if !says(one(t, got, "x/a: TestA"), "the useful message") || !says(one(t, got, "x/a: TestC"), "got 1") {
		t.Errorf("go: got %+v", got)
	}
	ctest := "1/2 Test #1: cart ......***Failed    0.00 sec\n" + chatter + "cart.cpp:12: Failure\nExpected: 3\n  Actual: 4\n" + chatter + "\n50% tests passed, 1 tests failed out of 2\n"
	if f := one(t, Parse(ctest), "cart"); !says(f, "cart.cpp:12: Failure") || !says(f, "Actual: 4") {
		t.Errorf("ctest: got %+v", f)
	}
	late := "1/2 Test #1: cart ......***Failed    0.00 sec\ncart.cpp:12: Failure: total is 3, not 4\n" + chatter + "Summary: 1 failed, 0 errors\n50% tests passed\n"
	if f := one(t, Parse(late), "cart"); !says(f, "total is 3, not 4") || !says(f, "Summary: 1 failed") {
		t.Errorf("ctest with output after the failure: got %+v", f)
	}
	golang = "=== RUN   TestD\n    d_test.go:5: the real problem\n" + strings.Repeat("    d_test.go:9: cleanup step\n", 30) + "--- FAIL: TestD (0.00s)\nFAIL\nFAIL\tx/d\t0.1s\n"
	if f := one(t, Parse(golang), "x/d: TestD"); !says(f, "the real problem") || len(f.Detail) < 10 {
		t.Errorf("go with output after the failure: got %+v", f)
	}
	gtest := "[ RUN      ] CartTest.Adds\ncart.cpp:12: Failure\nExpected: 3\n[  FAILED  ] CartTest.Adds (0 ms)\n" + chatter + "[  FAILED  ] 1 test, listed below:\n[  FAILED  ] CartTest.Adds\n\n 1 FAILED TEST\n"
	if got = Parse(gtest); len(got) != 1 || !says(got[0], "Expected: 3") {
		t.Errorf("GoogleTest: got %+v", got)
	}
}

func TestOneLineFailuresDontSwallowTheNext(t *testing.T) {
	log := "FAIL: economy (gold is negative)\nPASS: map\nFAILED trade_routes\n[FAIL] still_test.gd\n" + strings.Repeat("cleaning up\n", 30)
	if n := Tests(Parse(log)); !slices.Equal(n, []string{"economy (gold is negative)", "trade_routes", "still_test.gd"}) {
		t.Errorf("got %q", n)
	}
}

func TestThousandsOfErrorsAreQuick(t *testing.T) {
	var a, b strings.Builder
	for i := 0; i < 30_000; i++ {
		fmt.Fprintf(&a, "src/file%d.ts(%d,7): error TS2322: Type 'string' is not assignable to type 'number'.\n", i, i)
		fmt.Fprintf(&b, "error: cannot find value\n  --> src/lib.rs:%d:5\n\n", i)
	}
	for _, log := range []string{a.String(), b.String()} {
		start := time.Now()
		text, _ := Render(log, "log 1", true)
		if d := time.Since(start); d > 30*time.Second {
			t.Errorf("30,000 errors took %s", d)
		}
		if !strings.Contains(text, "30000 errors") || len(text) > MaxReport {
			t.Errorf("%d bytes:\n%.300s", len(text), text)
		}
	}
}

func TestGuessesKeepTheirMessage(t *testing.T) {
	log := noise(200) + "a.c:1:2: error: bad\n" + noise(20) + "Traceback (most recent call last):\n  File \"x.py\", line 3, in <module>\n    main()\nValueError: the save file is empty\n" + noise(50)
	text, _ := Render(log, "log 1", true)
	if !strings.Contains(text, "ValueError: the save file is empty") || !strings.Contains(text, "a.c:1:2: error: bad") {
		t.Errorf("got\n%s", text)
	}
	got := Parse("FAILED web\nFAILED tests/test_web_socket.py::test_open - boom\nFAIL tests/test_web_socket.py\n")
	if len(got) != 2 {
		t.Errorf("only a file whose tests are named may be left out: %+v", got)
	}
}

func TestOutputOfSeveralPackages(t *testing.T) {
	log := ""
	for _, l := range strings.Split(strings.TrimSpace(sample(t, "vitest")), "\n") {
		log += "packages/shop test: " + l + "\n"
	}
	if n := Tests(Parse(log)); !slices.Equal(n, []string{"src/cart.test.js > cart > adds numbers", "src/cart.test.js > cart > has a name"}) {
		t.Errorf("got %q", n)
	}
}
