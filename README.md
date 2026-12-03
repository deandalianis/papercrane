# dean-agent-workflow

A Claude Code plugin for working on a project with several AI agents at once:

- Work is tracked as items in [Plane](https://plane.so).
- Each item has its own branch and worktree.
- A fresh agent reviews the code before it is merged.
- Branches are rebased on `main` and pushed to it, with no pull requests.
- One chat can coordinate several item sessions running side by side, and pause and
  resume them.
- Agents may create work items themselves, and each item's difficulty picks the
  model and effort its agents run on.

## What is in it

| Part | What it does |
| --- | --- |
| `pick-up-item` skill | Checks an item is ready, moves it to In Progress, makes the worktree, or resumes an item whose session stopped. |
| `review-work` skill | Has a fresh agent review the changes before merging. |
| `merge-branch` skill | Rebases on `origin/main`, re-tests when needed and pushes to `main`. |
| `finish-item` skill | Moves the item to Done, removes the worktree, hands over the session. |
| `archive-session` skill | Checks a finished session, archives it and removes what it left. |
| `coordinate-items` skill | Runs several items at once, each in its own session; reads their statuses, archives finished ones at once, sweeps for leftovers and, when told to keep going, keeps starting ready items. |
| `pause-work` skill | Pauses the whole project or one item at a safe point and resumes it later, in an item's session or a coordinator's chat. The pause is kept in `.git/dean-agent-workflow/pause.json` (shared by all worktrees, never committed) by `hooks/pause_state.py`. |
| `plan-in-plane` skill | Writes work items, headings, epics and cycles in one style, each item rated easy, medium or hard. |
| `model-and-effort.md` | Maps an item's difficulty to the model and effort its session, reviewer and helpers run on. |
| `adopt-workflow` skill | Sets up a project for the workflow. |
| SessionStart hook | Shows the core rules at the start of every session in a project that uses the workflow. |
| UserPromptSubmit hooks | When a newer version is installed while a session runs, tell that session once to re-read the skills from the new folder; while work is paused, remind every session in the project with each message. |
| PreToolUse hook | Refuses `git stash`, forced or mirror pushes, deleting or overwriting `main`, `git branch -D`, `git worktree remove --force`, `git worktree add` for paused work, discarding changes in the repository folder (`reset --hard`, `clean -f`, `checkout`/`restore` of paths), git aliases set on the command line, and commits whose subject lacks `[KEY-<number>]`. It also looks inside `bash -c`, `cmd /c` and `powershell -Command`, and guards the Bash, PowerShell and terminal tools. |

The hooks do nothing in a project that has not switched the workflow on.

## Needs

- Claude Code, with the Plane MCP server connected.
- Python 3 on the PATH as `python`, for the hooks.
- Git, with an `origin` remote that agents can push to.

## Install

The plugin installs from its private GitHub repository, so Git on the computer must be
signed in to GitHub. In a Claude Code session:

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

## Tests

```
python -m unittest discover -s tests
```

The tests also check that every link between skills, and every section one skill names
in another, still exists. After changing a skill or a hook, run the tests and raise `version` in `.claude-plugin/plugin.json`,
so that installed copies update.
