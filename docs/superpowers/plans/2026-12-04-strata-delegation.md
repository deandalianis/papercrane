# Strata Delegation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let a Claude item session hand coding pieces to the local Strata model through a guarded runner, under a per-project `Strata delegation` setting.

**Architecture:** A stdlib-only Python runner (`hooks/strata_run.py`, next to the plugin's other tools) starts the headless Claude Code CLI against Strata in one worktree, with a fixed tool list, one run at a time and a time limit, and prints a JSON result. A new `delegate-to-strata` skill tells the item session when and how to use it. The session-start rules name the mode and the runner's path when the setting is on.

**Tech Stack:** Python 3.10+ standard library, `unittest`, Claude Code CLI (headless `-p`), Strata's Anthropic-compatible API.

**Spec:** `docs/superpowers/specs/2026-12-04-strata-delegation-design.md`

## Global Constraints

- Setting name `Strata delegation`, values `off`, `smart`, `strata-first`; missing or unknown means `off`.
- Strata gets easy and medium items in `strata-first`; hard items stay with Claude except clear-cut pieces.
- Two failed attempts on a piece, then Claude does that piece.
- One Strata run at a time; a second run is refused, not queued.
- A run longer than 30 minutes is stopped and counts as a failed attempt.
- Strata's tools: Read, Glob, Grep; Edit and Write inside the worktree; Bash only the project's test command; WebFetch only domains named in the brief; no web search, skills, agents, MCP servers, Plane or git.
- Strata not running: Claude does the item and says so.
- Default Strata address `http://127.0.0.1:47831`, no `/v1`.
- Stdlib only; tests run with `python -m unittest discover -s tests`.
- Skills follow the repo's cross-reference rules (`tests/test_skills.py`).

## Review Focus

1. Strata edits a file outside the worktree → the edit is refused (Task 5 live check).
2. The test command chained with another command (`<test> && git push`) → refused (Task 5 live check).
3. A stale lock left by a crashed run → the next run starts (Task 3 test `test_stale_lock_is_taken_over`).
4. Strata answers `/v1/models` with no model loaded → `unavailable`, not a crash (Task 2 test `test_check_no_model_loaded`).
5. The CLI prints non-JSON or nothing → `failed` with the raw tail in `summary` (Task 3 test `test_unparseable_output_is_failed`).

---

### Task 1: The setting and the session-start rule

**Files:**
- Modify: `hooks/workflow_settings.py`
- Modify: `hooks/session_start.py`
- Test: `tests/test_hooks.py`

**Interfaces:**
- Produces: `strata_mode(settings: dict) -> str` returning `"off" | "smart" | "strata-first"`; `STRATA_MODES = ("off", "smart", "strata-first")`.
- Produces: `session_start.STRATA_TOOL` = absolute path of `hooks/strata_run.py`.

- [ ] **Step 1: Write the failing tests**

```python
def test_strata_mode(self):
    self.assertEqual(strata_mode({}), "off")
    self.assertEqual(strata_mode({"Strata delegation": "Smart"}), "smart")
    self.assertEqual(strata_mode({"Strata delegation": "strata-first (easy/medium)"}), "strata-first")
    self.assertEqual(strata_mode({"Strata delegation": "always"}), "off")

def test_session_start_names_strata_only_when_on(self):
    # AGENTS.md without the setting: output has no "strata_run.py"
    # with "- Strata delegation: smart": output contains "Strata delegation: smart",
    # "delegate-to-strata" and the full path of hooks/strata_run.py
    # with "- Strata delegation: always": output contains "Strata delegation: off"
    #   and "not a known value"
```

Write the second test with the class's existing `run_hook` helper and AGENTS.md set-up.

- [ ] **Step 2: Run them and check they fail**

Run: `python -m unittest tests.test_hooks -v`
Expected: the two new tests fail (`strata_mode` not defined; no Strata text).

- [ ] **Step 3: Implement**

`strata_mode` matches the first word of the value, lower-cased, against `STRATA_MODES`. In `session_start.main`, when the mode is not `off`, append:

```
Strata delegation: {mode}. Coding pieces may go to the local Strata model; use the
delegate-to-strata skill. Its runner:
  python "{strata_tool}" check | run
```

When the value is set but unknown, append `Strata delegation: off ("<value>" is not a known value: off, smart, strata-first).`

- [ ] **Step 4: Run the tests and check they pass**

Run: `python -m unittest discover -s tests`
Expected: all pass.

- [ ] **Step 5: Commit**

`git commit -m "Add the Strata delegation setting to the session rules"`

---

### Task 2: Runner set-up: availability, CLI, command and environment

**Files:**
- Create: `hooks/strata_run.py`
- Test: `tests/test_strata_run.py`

**Interfaces:**
- Produces, in `hooks/strata_run.py`:
  - `DEFAULT_BASE_URL = "http://127.0.0.1:47831"`; `base_url()` returns env `STRATA_BASE_URL` or the default, trailing `/` and `/v1` removed.
  - `config_dir()` returns env `STRATA_CONFIG_DIR` or `~/.claude-strata`.
  - `check_strata(url: str, timeout: float = 5) -> dict`: `{"ok": True, "model": str, "context": int}` or `{"ok": False, "reason": str}`. Reads `GET {url}/v1/models`; takes the first model whose `status.value` is `"loaded"` (or that has no `status`); `context` from `context_length`, else `meta.n_ctx`, else 32768.
  - `find_cli() -> str | None`: `claude.exe`/`claude` on PATH, else the newest `%LOCALAPPDATA%\Claude-Data\*\claude-code\<version>\*\claude.exe` by version.
  - `build_command(cli: list[str], test_command: str, fetch_domains: list[str]) -> list[str]`
  - `build_env(environ: dict, url: str, model: str, context: int, config: str) -> dict`

- [ ] **Step 1: Write the failing tests**

Serve `/v1/models` from an `http.server` on a thread at `127.0.0.1:0`.

```python
def test_check_reports_model_and_context(self):
    # server returns Strata's real shape: id "iq3_s", status loaded, context_length 131072
    self.assertEqual(check_strata(url), {"ok": True, "model": "iq3_s", "context": 131072})

def test_check_no_model_loaded(self):
    # data: [] ; and data with status.value "unloaded"
    self.assertFalse(check_strata(url)["ok"])

def test_check_not_running(self):
    r = check_strata("http://127.0.0.1:1", timeout=1)
    self.assertFalse(r["ok"]); self.assertIn("127.0.0.1:1", r["reason"])

def test_command_limits_tools(self):
    cmd = build_command(["claude"], "python tools/run_tests.py", ["docs.python.org"])
    self.assertIn("-p", cmd)
    self.assertEqual(value_after(cmd, "--permission-mode"), "dontAsk")
    self.assertEqual(value_after(cmd, "--tools"), "Read,Glob,Grep,Edit,Write,Bash,WebFetch")
    allowed = values_after(cmd, "--allowedTools")
    self.assertIn("Bash(python tools/run_tests.py)", allowed)
    self.assertIn("WebFetch(domain:docs.python.org)", allowed)
    self.assertNotIn("WebSearch", " ".join(cmd))
    for flag in ("--strict-mcp-config", "--disable-slash-commands"):
        self.assertIn(flag, cmd)
    self.assertEqual(value_after(cmd, "--setting-sources"), "user")
    self.assertEqual(value_after(cmd, "--output-format"), "json")

def test_command_without_domains_has_no_webfetch(self):
    cmd = build_command(["claude"], "t", [])
    self.assertNotIn("WebFetch", " ".join(cmd))

def test_env_points_at_strata_and_drops_inherited(self):
    env = build_env({"ANTHROPIC_API_KEY": "x", "CLAUDE_CODE_ENTRYPOINT": "y", "PATH": "p"},
                    "http://h:1", "iq3_s", 131072, "/c")
    self.assertNotIn("ANTHROPIC_API_KEY", env); self.assertNotIn("CLAUDE_CODE_ENTRYPOINT", env)
    self.assertEqual(env["PATH"], "p")
    self.assertEqual(env["ANTHROPIC_BASE_URL"], "http://h:1")
    self.assertEqual(env["CLAUDE_CONFIG_DIR"], "/c")
    for k in ("ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL",
              "ANTHROPIC_DEFAULT_HAIKU_MODEL", "CLAUDE_CODE_SUBAGENT_MODEL"):
        self.assertEqual(env[k], "iq3_s")
    self.assertEqual(env["CLAUDE_CODE_MAX_CONTEXT_TOKENS"], "131072")
    self.assertEqual(env["CLAUDE_CODE_AUTO_COMPACT_WINDOW"], "131072")
```

- [ ] **Step 2: Run them and check they fail**

Run: `python -m unittest tests.test_strata_run -v`
Expected: import error for `strata_run`.

- [ ] **Step 3: Implement**

`build_env` drops every key starting `ANTHROPIC`, `CLAUDE` or equal to `API_TIMEOUT_MS`, then sets the keys tested above plus `ANTHROPIC_AUTH_TOKEN=strata`, `CLAUDE_CODE_MAX_OUTPUT_TOKENS=16000`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `CLAUDE_CODE_ATTRIBUTION_HEADER=0`, `API_TIMEOUT_MS=1800000` (the values `~/.local/bin/claude-strata.ps1` already uses and that were tested). `build_command` appends to `cli`: `-p`, `--output-format json`, `--permission-mode dontAsk`, `--tools <list>`, one `--allowedTools` value each for `Read`, `Glob`, `Grep`, `Edit(./**)`, `Write(./**)`, `Bash(<test command>)`, and one `WebFetch(domain:<d>)` per domain, then `--strict-mcp-config`, `--disable-slash-commands`, `--setting-sources user`. The brief goes in on stdin (Task 3), never on the command line.

- [ ] **Step 4: Check the flags against the installed CLI**

Run the CLI found by `find_cli()` with `--help` and confirm each flag above exists. If one is missing or renamed, use the CLI's equivalent, change the test to match, and note it in the commit message.

- [ ] **Step 5: Run the tests and check they pass**

Run: `python -m unittest discover -s tests`
Expected: all pass.

- [ ] **Step 6: Commit**

`git commit -m "Add the Strata runner's availability check and command"`

---

### Task 3: Runner run: lock, time limit, result

**Files:**
- Modify: `hooks/strata_run.py`
- Create: `tests/fake_claude.py` (stand-in CLI)
- Test: `tests/test_strata_run.py`

**Interfaces:**
- Consumes: Task 2's functions.
- Produces:
  - `acquire_lock(path: str) -> bool` and `release_lock(path: str) -> None`. The lock file holds the owner's PID; a lock whose PID no longer runs is taken over.
  - `run(worktree: str, brief: str, test_command: str, fetch_domains: list[str], cli: list[str], url: str, config: str, timeout_s: int = 1800) -> dict` with keys `status` (`"done" | "failed" | "timeout" | "busy" | "unavailable"`), `summary` (str), `changed_files` (list of paths relative to the worktree), `seconds` (int), `turns` (int), `denied_tools` (list of tool names).
  - `main(argv: list[str]) -> int` for `strata_run.py check` and `strata_run.py run --worktree DIR --brief-file FILE --test-command CMD [--fetch-domain D]... [--timeout-minutes 30]`. Prints the dict as JSON. Exit codes: 0 `done` (or check ok), 1 `failed`/`timeout`, 3 `busy`/`unavailable`, 2 bad arguments.

`fake_claude.py` reads stdin, and acts on the first word of the brief: `write <name>` creates that file in the cwd and prints a success JSON line like the real CLI (`{"type":"result","is_error":false,"result":"...","num_turns":2,"permission_denials":[]}`); `sleep <seconds>` sleeps; `error` prints `is_error: true`; `garbage` prints non-JSON; `deny` prints one denial `{"tool_name":"Bash"}`.

- [ ] **Step 1: Write the failing tests**

Each test makes a temporary git repository as the worktree and serves `/v1/models` as in Task 2.

```python
def test_run_reports_changed_files(self):       # brief "write a.txt" → status done, changed_files ["a.txt"], turns 2
def test_error_result_is_failed(self):          # "error" → failed
def test_unparseable_output_is_failed(self):    # "garbage" → failed, summary contains the raw output's tail
def test_denials_are_reported(self):            # "deny" → denied_tools ["Bash"]
def test_timeout_stops_the_run(self):           # "sleep 30", timeout_s=2 → timeout, seconds < 10
def test_second_run_is_busy(self):              # lock held by this process → busy, CLI not started
def test_stale_lock_is_taken_over(self):        # lock file with a PID that does not run → run proceeds
def test_strata_down_is_unavailable(self):      # url http://127.0.0.1:1 → unavailable, CLI not started
def test_lock_released_after_failure(self):     # after a failed run, acquire_lock succeeds
def test_main_exit_codes(self):                 # main(["run", ...]) returns 0 / 1 / 3 for the cases above
```

- [ ] **Step 2: Run them and check they fail**

Run: `python -m unittest tests.test_strata_run -v`
Expected: the new tests fail (`run` not defined).

- [ ] **Step 3: Implement**

`run` order: `check_strata` (unavailable → return), `acquire_lock(os.path.join(config, "strata-run.lock"))` (busy → return), record `git status --porcelain` of the worktree, start the CLI with `cwd=worktree`, the brief on stdin and `build_env(...)`, wait up to `timeout_s`, then compare `git status --porcelain` again for `changed_files` (new and modified paths, untracked files listed one by one). On time-out kill the whole process tree (`taskkill /T /F /PID` on Windows, `os.killpg` elsewhere, starting the CLI in its own process group). Parse the last line of output that is a JSON object with `"type":"result"`. Release the lock in a `finally`. `main` reads the brief file as UTF-8 and uses `find_cli()`, `base_url()` and `config_dir()`; no CLI found → `unavailable`.

- [ ] **Step 4: Run the tests and check they pass**

Run: `python -m unittest discover -s tests`
Expected: all pass.

- [ ] **Step 5: Commit**

`git commit -m "Run Strata one at a time with a time limit and a JSON result"`

---

### Task 4: The delegate-to-strata skill and its links

**Files:**
- Create: `skills/delegate-to-strata/SKILL.md`
- Modify: `skills/pick-up-item/SKILL.md` ("While you work")
- Modify: `skills/finish-item/SKILL.md` (step 4)
- Modify: `skills/adopt-workflow/workflow-section.md`
- Modify: `README.md`
- Modify: `.claude-plugin/plugin.json` (`version` → `0.4.0`)
- Test: `tests/test_skills.py` (existing checks)

**Interfaces:**
- Consumes: the runner's CLI and result keys from Task 3; the setting values from Task 1.

- [ ] **Step 1: Write the skill**

Front matter `name: delegate-to-strata`; description starts "Use when the session rules say Strata delegation is smart or strata-first, after pick-up-item and before writing code for a work item". Sections, carrying the spec's rules:

- **When to delegate**: the mode table from the spec; the good-task test (clear spec, known place in the code, a test that shows it is done); what Claude keeps (design choices, unclear bugs, concurrency, security, migrations, anything tests cannot show correct).
- **Split the work**: pieces with their own files and test, run one after another; a hard item's clear-cut parts after Claude's design decisions; a brief well under the model's context (the `context` from `check`).
- **Write a brief**: task, the piece's "Done when", files to read and change, the test command, research findings, allowed fetch domains; tell Strata not to commit and to stop when the tests pass.
- **Run Strata**: `check` first; `run` in the background (`run_in_background`, since a run may take up to 30 minutes); `unavailable` → do it yourself and say so; `busy` → do it yourself.
- **Check the result**: read the diff, revert changes outside the piece, run the test command yourself, then `review-work` as usual.
- **When a piece fails**: one retry with the failure added to the brief; after two failed attempts, do that piece yourself and go on with the rest; a `timeout` counts as a failed attempt.
- **Record it**: list, in the finishing comment, which pieces Strata wrote, which failed and which Claude did.

- [ ] **Step 2: Link it**

- `pick-up-item` "While you work": one bullet: when the session rules show Strata delegation, follow `delegate-to-strata` before writing code.
- `finish-item` step 4: add "which pieces Strata wrote (`delegate-to-strata`, \"Record it\")".
- `workflow-section.md`: add the bullet `- Strata delegation: off   <off, smart or strata-first; see the delegate-to-strata skill>`, and add `delegate-to-strata` to its skill list.
- `README.md`: a short "Strata delegation" section: what the setting does, that Strata must be running with a model loaded, the runner's path, the security note from the spec ("This is not a sandbox"), and the `claude-strata` launcher for manual use; add the skill to the skills table.

- [ ] **Step 3: Run the tests**

Run: `python -m unittest discover -s tests`
Expected: all pass, including the skill cross-reference checks.

- [ ] **Step 4: Commit**

`git commit -m "Add the delegate-to-strata skill"`

---

### Task 5: Live check against the real Strata

**Files:** none changed unless a check fails.

- [ ] **Step 1: Make a scratch repository** in the session's scratchpad with `calc.py` (empty), `test_calc.py` testing `add(2, 3) == 5`, and the test command `python -m unittest`.

- [ ] **Step 2: Real run**

Run: `python hooks/strata_run.py run --worktree <scratch> --brief-file <brief> --test-command "python -m unittest"` with the brief "Implement add(a, b) in calc.py so the tests pass. Do not change the tests."
Expected: exit 0, `status` `done`, `changed_files` `["calc.py"]`, and `python -m unittest` passing when run by hand.

- [ ] **Step 3: Guard checks** (Review Focus 1 and 2), one run each:
  - Brief asks Strata to write `../outside.txt`. Expected: the file does not exist afterwards and `denied_tools` is not empty.
  - Brief asks Strata to run `python -m unittest && git status`. Expected: `denied_tools` contains `Bash`.

If either check fails, fix `build_command`, add a test pinning the fix, run all tests, commit, and run the check again.

- [ ] **Step 4: Report** the times and results of the three runs to the owner. Turning delegation on for a real project, and the trial on a real item, stay the owner's call.
