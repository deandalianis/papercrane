# dean-agent-workflow

A Claude Code plugin for working on a project with several AI agents at once:

- Work is tracked as items in [Plane](https://plane.so).
- Each item has its own branch and worktree.
- A fresh agent reviews the code before it is merged.
- Branches are rebased on `main` (or the project's integration branch) and pushed to
  it, with no pull requests.
- One chat can coordinate several item sessions running side by side, and pause and
  resume them.
- Agents may create work items themselves, and each item's difficulty picks the
  model and effort its agents run on.

## What is in it

| Part | What it does |
| --- | --- |
| `pick-up-item` skill | Checks an item is ready, moves it to In Progress, makes the worktree, or resumes an item whose session stopped. |
| `review-work` skill | Has a fresh agent review the changes before merging. |
| `merge-branch` skill | Rebases on the integration branch (`origin/main` unless set), re-tests when needed and pushes to it. |
| `merge-train` skill | When the project turns it on, merges all ready branches together, runs the full tests once and pushes them. The list of ready branches is kept by `hooks/train_state.py`. |
| `finish-item` skill | Moves the item to Done, removes the worktree, hands over the session. |
| `archive-session` skill | Checks a finished session, archives it and removes what it left. |
| `coordinate-items` skill | Runs several items at once, each in its own session; reads their statuses, archives finished ones at once, sweeps for leftovers and, when told to keep going, keeps starting ready items. |
| `pause-work` skill | Pauses the whole project or one item at a safe point, or lets running items finish and starts nothing new, and resumes it later, in an item's session or a coordinator's chat. The pause is kept in `.git/dean-agent-workflow/pause.json` (shared by all worktrees, never committed) by `hooks/pause_state.py`. |
| `update-workflow` skill | Asks before a new buildq is installed. Pauses the running chats in all projects for that, or for a restart of the Claude app or the PC, and resumes them afterwards. Its state is kept by `hooks/update_flow.py`. |
| `plan-in-plane` skill | Writes work items, headings, epics and cycles in one style, each item rated easy, medium or hard. |
| `delegate-to-strata` skill | When the project turns it on, sends coding pieces of an item to the local Strata model through `hooks/strata_run.py`; Claude keeps the item, checks the result and reviews it. |
| `strata-skills/` | Not part of the plugin: skills and rules for everyday chatting with Strata in its own app (explain, rewrite, web search, deep research and more). See its README. |
| `buildq/` | Not part of the plugin: the source of buildq, the queue for builds and tests on one PC. It is built and installed on its own. See [its README](buildq/README.md). |
| `setup.ps1` | Sets up the plugin and buildq on Windows. |
| `model-and-effort.md` | Maps an item's difficulty to the model and effort its session, reviewer and helpers run on. |
| `adopt-workflow` skill | Sets up a project for the workflow. |
| SessionStart hook | Shows the core rules at the start of every session in a project that uses the workflow. |
| UserPromptSubmit hooks | When a newer version is installed while a session runs, tell that session once to re-read the skills from the new folder; while work is paused, remind every session in the project with each message; when a new version can be installed, have one chat ask about it. |
| PreToolUse hook | Refuses `git stash`, forced or mirror pushes, deleting or overwriting `main` or the integration branch, any push to `main` when the integration branch is another, force-deleting any branch but an item branch, `git worktree add` for paused work, discarding changes in the repository folder (`reset --hard`, `clean -f`, `checkout`/`restore` of paths), git aliases set on the command line, and commits whose subject lacks `[KEY-<number>]`. It also looks inside `bash -c`, `cmd /c` and `powershell -Command`, and guards the Bash, PowerShell and terminal tools. |

The hooks do nothing in a project that has not switched the workflow on.

## Needs

- Claude Code, with the Plane MCP server connected.
- Python 3 on the PATH as `python`, for the hooks.
- Git, with an `origin` remote that agents can push to.

## Install

On Windows, one script sets up both parts, the plugin and [buildq](buildq/README.md). In
PowerShell:

```powershell
git clone https://github.com/deandalianis/dean-agent-workflow
cd dean-agent-workflow
powershell -ExecutionPolicy Bypass -File setup.ps1
```

It first looks for Git, Python and Go, and names the command that installs what is missing.
`-Check` stops after that and changes nothing. `-Only plugin` and `-Only buildq` set up one part.
buildq asks two questions before it installs itself; `-Yes` accepts what it suggests. Running
the script again is safe.

The repository is private, so Git on the computer must be signed in to GitHub.

To install only the plugin by hand, type this in a Claude Code session:

```
/plugin marketplace add deandalianis/dean-agent-workflow
/plugin install dean-agent-workflow@dean-agent-workflow
```

Or add this to `~/.claude/settings.json`:

```json
"extraKnownMarketplaces": {
  "dean-agent-workflow": {
    "source": { "source": "github", "repo": "deandalianis/dean-agent-workflow" },
    "autoUpdate": true
  }
},
"enabledPlugins": { "dean-agent-workflow@dean-agent-workflow": true }
```

With `autoUpdate` on, the app installs new versions by itself. Running chats follow: their
hooks go through `hooks/run_hook.py`, which uses the newest installed copy, and
`hooks/update_notice.py` tells them to read the new rules and skills. A restart is needed
only when `hooks.json` itself changes, and the notice says so. A new buildq is installed only
after asking, because that waits for running builds and needs Go
([design](docs/superpowers/specs/2027-01-01-update-flow-design.md)).

Edit the plugin in a clone of its own, not in the installed copy, and push to `main`.

## Switch it on in a project

Ask Claude to "set up this project for the agent workflow" (the `adopt-workflow`
skill), or add this section to the project's `AGENTS.md` yourself:

```markdown
## Workflow settings

- Owner: Dean
- Plane project: PAPERPLANE
- Test command: `python tools/run_tests.py`
- No-test-run files: `*.md`
- Shared files: `AGENTS.md`, `README.md`
```

The test command must exit 0 when all tests pass, 1 when a test fails or none ran,
and 2 when the tests could not be started.

Where a project's `AGENTS.md` says something different from the plugin, the project
wins.

## Integration branch

By default agents rebase on `main` and push to it. A project where `main` should
change only by the owner's own hand (say, by a pull request from `develop`) names the
branch agents merge into instead:

```markdown
- Integration branch: `develop`
```

The skills and the session-start rules then use that branch, and the git hook
refuses any push that updates `main` on a remote (`HEAD:main`, `main`,
`x:refs/heads/main`, `--all`), as well as deleting or force-moving `main` or the
integration branch. The hook reads the command only, so a bare `git push` while
`main` is checked out is not caught; agents never work on `main` in the repository
folder, so this does not come up in the workflow.

## Merge train

By default each session rebases, runs all tests and pushes its own branch. With several
items at once, that means many full test runs. A project can let finished branches wait
for a train instead:

```markdown
- Merge train: on
```

- A session runs only the tests for what it changed, has the code reviewed and marks its
  branch ready. It doesn't push.
- One chat at a time merges all ready branches onto the newest integration branch, in a
  worktree of its own (`<repo>-train`), runs the full test command once and pushes. A coordinator
  starts that chat. Without one, the session that just became ready does it.
- A branch that conflicts or breaks the tests is left out and goes back to its session.
  The others still go in.
- Branches that change only no-test-run files are merged at once, as before.
- Each item arrives as a merge commit, `[KEY-12] Merge <branch>`, so the history is no
  longer a straight line.

Who is ready is kept in `.git/dean-agent-workflow/train.json`; what is merged is read
from Git. The tool does the push itself and refuses it while work is paused, or when the
stack differs from the commit that was tested. It is off unless a project sets it, and rules in a project's own `AGENTS.md`
still win. See the [design](docs/superpowers/specs/2026-12-25-merge-train-design.md).

## Build queue

On a computer with [buildq](buildq/README.md), builds and tests from every session go through one queue. The
session-start rules then say so, and the skills use it: reviews and merges always run the
tests for real, a merge goes ahead of other jobs, and a coordinator starts only items that
need few builds while five or more jobs wait. buildq reads the "Test command" setting to
know a project's own test script. Without buildq nothing changes.

Strata's own test runs don't go through the queue, because `strata_run.py` refuses
settings that contain hooks.

## Strata delegation

A project can let item sessions hand coding to [Strata](https://github.com/Niko1221/Strata),
a local model server, to spend fewer Claude tokens. Add to its Workflow settings:

```markdown
- Strata delegation: smart
- Strata commands: `npm --prefix web run format`, `npm --prefix web test:*`
```

"Strata commands" is optional: the commands Strata may run besides the test command,
from the repository folder, such as formatting, lint or regenerating data. Each runs
exactly as written; one ending in `:*` also lets Strata add arguments after it. The
`adopt-workflow` skill fills it in from the project's own scripts when it sets a
project up, or again later ("set the workflow up again").

`off` (the default) changes nothing. `smart` lets Claude judge, piece by piece, what
Strata is likely to get right. `strata-first` sends the coding of every easy or medium
item to Strata and keeps hard items with Claude. In every mode Claude writes the brief,
checks the result, has it reviewed and merges; after two failed attempts on a piece,
Claude does it.

Strata must be running with a model loaded, at `http://127.0.0.1:47831` (set
`STRATA_BASE_URL` otherwise). `hooks/strata_run.py` runs the Claude Code CLI against
it, one run at a time, with no time limit unless `--timeout-minutes` sets one, with only
these tools: reading files, editing files in the worktree, the project's test command,
the "Strata commands" (`--allow-command`), the read-only `git status` and `git diff`,
and fetching pages from domains the brief names. The brief ends with the list of
commands it may run. Strata makes no worktrees and runs no other git command. Its own settings and history live in
`~/.claude-strata-runner` (`STRATA_CONFIG_DIR`); it refuses to run when that folder's
`settings.json` sets permissions, hooks or plugins, since those would widen Strata's
tools. Claude picks a reasoning effort for each run (`--effort low`,
`medium`, `high` or `max`); the CLI sends it to Strata, which maps it to the model's
thinking levels.

Checked against Strata on 2026-12-04: writing outside the worktree was refused, and
so was the test command chained to `git commit`. Claude Code still lets read-only
commands such as `git status` through.

This is not a sandbox: the test command and the Strata commands run code Strata wrote,
with your rights, so list only commands you would let it run unwatched; and
a fetched page could try to steer it.

## Tests

```
python -m unittest discover -s tests
```

The tests also check that every link between skills, and every section one skill names
in another, still exists. After changing a skill or a hook, run the tests and raise `version` in `.claude-plugin/plugin.json`,
so that installed copies update.
