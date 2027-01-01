# The workflow plugin

What each part does, and the settings of a project. Start with the [README](../README.md).

## Parts

| Part | What it does |
| --- | --- |
| `pick-up-item` skill | Checks an item is ready, moves it to In Progress, makes the worktree, or resumes an item whose session stopped. |
| `review-work` skill | Has a fresh agent review the changes before merging. |
| `merge-branch` skill | Rebases on the integration branch (`origin/main` unless set), re-tests when needed and pushes to it. |
| `merge-train` skill | When the project turns it on, merges all ready branches together, runs the full tests once and pushes them. The list of ready branches is kept by `hooks/train_state.py`. |
| `finish-item` skill | Moves the item to Done, removes the worktree, hands over the session. |
| `archive-session` skill | Checks a finished session, archives it and removes what it left. |
| `coordinate-items` skill | Runs several items at once, each in its own session; reads their statuses, archives finished ones at once, sweeps for leftovers and, when told to keep going, keeps starting ready items. |
| `pause-work` skill | Pauses the whole project or one item at a safe point, or drains it (running items finish, and nothing new starts), and resumes it later, in an item's session or a coordinator's chat. The pause is kept in `.git/papercrane/pause.json` (shared by all worktrees, never committed) by `hooks/pause_state.py`. |
| `update-workflow` skill | Asks before a new papercrane is installed. Pauses the running chats in all projects for that, or for a restart of the Claude app or the PC, and resumes them afterwards. Its state is kept by `hooks/update_flow.py`. |
| `plan-in-plane` skill | Writes work items, headings, epics and cycles in one style, each item rated easy, medium or hard. |
| `delegate-to-strata` skill | When the project turns it on, hands coding pieces of an item to an agent on Strata, which runs as a job in the queue; Claude keeps the item, checks the result and reviews it. |
| `model-and-effort.md` | Maps an item's difficulty to the model and effort its session, reviewer and helpers run on. |
| `adopt-workflow` skill | Sets up a project for the workflow. |
| SessionStart hook | Shows the core rules at the start of every session in a project that uses the workflow. |
| UserPromptSubmit hooks | When a newer version is installed while a session runs, tell that session once to re-read the skills from the new folder; while work is paused, remind every session in the project with each message; when a new version can be installed, have one chat ask about it. |
| PreToolUse hook | Refuses `git stash`, forced or mirror pushes, deleting or overwriting `main` or the integration branch, any push to `main` when the integration branch is another, force-deleting any branch but an item branch, `git worktree add` for paused work, discarding changes in the repository folder (`reset --hard`, `clean -f`, `checkout`/`restore` of paths), git aliases set on the command line, and commits whose subject lacks `[KEY-<number>]`. It also looks inside `bash -c`, `cmd /c` and `powershell -Command`, and guards the Bash, PowerShell and terminal tools. |


The hooks do nothing in a project that has not switched the workflow on.

## Switch it on in a project

Ask Claude to "set up this project for the agent workflow" (the `adopt-workflow`
skill), or add this section to the project's `AGENTS.md` yourself:

```markdown
## Workflow settings

- Owner: Sam
- Plane project: SHOP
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

Who is ready is kept in `.git/papercrane/train.json`; what is merged is read
from Git. The tool does the push itself and refuses it while work is paused, or when the
stack differs from the commit that was tested. It is off unless a project sets it, and rules in a project's own `AGENTS.md`
still win. See the [design](design/merge-train.md).

## Build queue

On a computer with [papercrane](queue.md), builds and tests from every session go through one queue. The
session-start rules then say so, and the skills use it: reviews and merges always run the
tests for real, a merge goes ahead of other jobs, and a coordinator starts only items that
need few builds while five or more jobs wait. papercrane reads the "Test command" setting to
know a project's own test script. Without the queue nothing changes.

## Agents on Strata

A project can let item sessions hand coding to agents on [Strata](https://github.com/Niko1221/Strata),
a local model server, to spend fewer Claude tokens. Add to its Workflow settings:

```markdown
- Strata delegation: smart
- Strata commands: `npm --prefix web run format`, `npm --prefix web test:*`
```

| Mode | What happens |
| --- | --- |
| `off` (default) | Nothing changes. |
| `smart` | Claude judges, piece by piece, what Strata is likely to get right. |
| `strata-first` | The coding of every easy or medium item goes to Strata. Claude keeps hard items. |

In every mode Claude writes the brief, checks the result, has it reviewed and merges. After
two failed attempts on a piece, Claude does it.

"Strata commands" is optional: what the agent may run besides the test command, such as
formatting or lint. Each runs exactly as written; one ending in `:*` also takes arguments.
`adopt-workflow` fills it in from the project's own scripts.

You need the queue, a model loaded in Strata at `http://127.0.0.1:47831` (or set
`STRATA_BASE_URL`), and the Claude Code CLI, which drives the agent. An agent is a job in the
queue: see [Agents on Strata](queue.md#agents-on-strata) for how it runs and what it may do.

## Models, effort and items at once

Each work item is rated easy, medium or hard. That decides which model its session and its
code reviewer run on, and how much they think. Choose on the status page under Settings,
"Claude sessions". The defaults:

| Work items | Starts on | Starting effort |
| --- | --- | --- |
| Easy | Sonnet | medium |
| Medium | Sonnet | medium |
| Hard | Opus | high |

![The settings on the status page](images/settings.jpg)

These are what a session starts with. If a review finds serious problems or its tests keep
failing, the same model tries again with the effort of the hard row. Only after a second
failed round does it also get the model of the hard row. Changes to money, sign-in, rights or
private data get the reviewer of a hard item, but not a stronger writer.

A chat that coordinates several items may correct a rating before the work starts, higher or
lower, and tells you why. On the page you can allow only lower ones, or have it ask you first
(`auto`, `lower` or `ask` in a project's settings).

The easy row is the least that an item gets, and the hard row the most, also when a session
struggles. Helpers that only read use a smaller model. There is no limit on how many items run
at once in a project, unless you set one.

A project can choose its own in its Workflow settings. What it leaves out comes from the page:

```markdown
- Easy items: Haiku, medium
- Hard items: Opus, xhigh
- Items at once: 3
- Ratings: ask
```

Running sessions keep what they have. A session can't get a stronger model or more effort than
the chat that starts it. `python hooks/work_choices.py` shows what holds in a project.

## Updates

With `autoUpdate` on, the Claude app installs new versions by itself. Running chats follow: their
hooks go through `hooks/run_hook.py`, which uses the newest installed copy, and
`hooks/update_notice.py` tells them to read the new rules and skills. A restart is needed
only when `hooks.json` itself changes, and the notice says so. A new queue is installed only
after asking, because that waits for running builds and needs Go
([design](design/update-flow.md)).
