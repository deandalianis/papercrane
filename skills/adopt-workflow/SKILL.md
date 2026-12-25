---
name: adopt-workflow
description: Use when asked to set up a project for the dean workflow, dean-agent-workflow, the agent workflow, or the Plane and worktree workflow ("set this up for dean workflow", "use the dean workflow here", "adopt the workflow"), in a new, empty or existing project or repository, to check or refresh the settings of a project that already uses it ("set it up again", "re-adopt", "update the workflow settings"), or to move a project's own copy of the workflow rules over to the plugin.
---

# Set up a project for the workflow

The workflow switches on in a repository whose AGENTS.md has a "Workflow settings"
section. This skill adds that section, a Plane project and a test command, in a
project that already has code or in a new, empty folder.

## Before you start

Look first, then ask, all at once and only what you could not find out yourself:

- Is the folder a Git repository? Does it have a `main` branch and an `origin`
  remote? Is there code, and in which language? Is there another long-lived branch
  that work goes into before `main` (such as `develop`, often the GitHub default
  branch)?
- Does AGENTS.md (or CLAUDE.md) exist, and does it already have a "Workflow settings"
  section or an old copy of the workflow rules? (For the latter, see
  "Moving an existing copy of the rules".)
- How are tests run? Look at the build files (`package.json`, `pyproject.toml`,
  `*.csproj`, `Cargo.toml`, `project.godot` and the like) and the CI files.
- How is the code formatted, linted and type-checked, and which files are generated
  by a script (sample data, types, fixtures)? The same files tell you, with the
  contributor notes; you need these for the Strata commands (below).
- Which Plane projects exist (`mcp__plane__project` list)? Is one an obvious match?

Then ask the owner only what is still open, with the question tool
(`AskUserQuestion`, several questions in one call, your suggestion first as
"(Recommended)"; see "Asking the owner" in `pick-up-item`): the owner's name, which Plane project (or a new one, with a suggested
identifier), where the repository should live if it has no remote, and the test
command if you could not settle it, and whether Strata delegation should be `off`,
`smart` or `strata-first` (`off` unless the owner runs Strata), and, when the project
has such a branch, whether agents should merge into it instead of `main` (the
"Integration branch" setting, below). If a section already
exists, say so and ask whether to check it and fill gaps rather than start again.

## Setting up again

On a project that already has the section, check each setting against the project as
it is now: the test command still runs, the shared files still exist, and the Strata
commands match the project's current scripts (add new ones, drop removed ones). Fill
in any setting the [section](workflow-section.md) has that the project lacks. Change
nothing else, and show the owner what you changed.

Ask before each step that creates something outside the repository (a Plane project,
a GitHub repository). Everything inside the repository you may do, then show the owner.

## Steps

1. **Repository.**
   - Empty or new folder: `git init -b main`. If there is no code yet, add a short
     README.md saying what the project is.
   - No `origin` remote: ask where it should live. With the owner's yes, create it
     (for example `gh repo create <name> --private --source . --remote origin`).
   - A `master` branch and no `main`: ask before renaming it.
2. **Plane project.** Use the one the owner named, or, with the owner's yes, create it
   (`mcp__plane__project`) with a short upper-case identifier, such as `PAPERPLANE`.
   Make sure it has exactly these states: Backlog, Todo, In Progress, Blocked, Done,
   Cancelled (`mcp__plane__state`). Add the missing ones; ask before renaming or
   removing a state that has items in it.
3. **Test command.** The workflow needs one command, run from the repository folder,
   that exits 0 when all tests pass, 1 when a test fails or none ran, and 2 when the
   tests could not be started. If the project's own command does not, add a small
   runner script (for example `tools/run_tests.py`) that wraps it and gives those
   codes. A new project with no tests yet gets a runner and one smoke test, so that
   "none ran" does not block every item.
4. **AGENTS.md.** Create it if it is missing, and make `CLAUDE.md` contain the single
   line `@AGENTS.md` (keep anything CLAUDE.md already says by moving it into
   AGENTS.md). Add the section from [workflow-section.md](workflow-section.md) near
   the top, filled in. Keep everything project-specific (folder layout, code
   conventions, how the code is built) in AGENTS.md as before; in a new project, add
   a short "Project" section with what you know. Fill in "Strata commands" as the
   next section says, even when Strata delegation is `off`, so that turning it on
   later needs nothing more. Add "Integration branch" only when agents merge into a
   branch other than `main` (see "Integration branch").
5. **Line endings.** If `.gitattributes` does not set them, add
   `* text=auto eol=lf` (say so; skip it if the project clearly needs CRLF files).
6. **Setup item.** Create a work item "Set up the agent workflow" (`plan-in-plane`),
   rated easy, and move it to In Progress.
7. **Commit and push.** Commit as `[KEY-<number>] Set up the agent workflow` and push
   to the integration branch (`main` unless the setting names another). In a new repository this is the first commit. Then move the setup item
   to Done with a comment on what was set up.
8. **Report.** Tell the owner what you set up, what you chose yourself (so they can
   change it) and that new sessions in this project now show the workflow's rules.

## Integration branch

The "Integration branch" setting names the branch agents rebase on and push to, such
as `develop`. Leave it out to use `main`. When it names another branch, the plugin's
git hook refuses every push that would update `main` on the remote, and any deleting
or force-moving of either branch: `main` then changes only when the owner merges the
integration branch into it by hand (for example by a pull request). Make sure the
branch exists on `origin` before setting it, and ask the owner before making it the
GitHub default branch.

## Merge train

`Merge train: on` makes finished branches wait for a train that merges, tests and pushes
them together (`merge-train`). It helps when several items run at once and the full
tests take long. Leave it `off` unless the owner asks for it. Before turning it on:

- AGENTS.md should say how to run a part of the tests, since item sessions then leave
  the full run to the train.
- Check whether AGENTS.md already has train rules of its own ("Ready to push", a train
  worktree, a `--train` option). Those win. Tell the owner, and leave the setting off
  unless the owner wants to move to the plugin's train.
- Each item then arrives as a merge commit. Check that the remote accepts those on the
  integration branch (GitHub's "Require linear history" refuses them).
- Let running items that already passed the full tests merge first.

## Strata commands

The "Strata commands" setting lists the commands the local Strata model may run
besides the test command (`delegate-to-strata`). You know the project: list what a
coder needs to finish a piece without Claude's help, written to run from the
repository folder, each in backticks:

- the formatter, in its writing form and its checking form;
- the linter, and the type check if it is separate from the build;
- scripts that regenerate checked-in files from code (sample data, generated types,
  fixtures, snapshots), which a change can make stale;
- the unit tests of each part, ending in `:*` so a single file can be run (such as
  `npm --prefix web test:*` or `uv run --directory pipeline pytest:*`).

Use forms that run from the repository folder without `cd`: `npm --prefix <dir>`,
`uv run --directory <dir>`, `cargo --manifest-path <dir>/Cargo.toml`,
`dotnet <verb> <dir>`, `make -C <dir>`. A command runs exactly as written; end it in
`:*` only where the added arguments are harmless (test file names, not paths to
write to).

Leave out anything that installs or downloads (`npm ci`, `pip install`, data
fetches), starts a server or never ends, builds or deploys a release, publishes,
pushes or touches git, deletes files, or needs secrets. Strata is not sandboxed: list
only commands you would let it run unwatched. Check that each listed command runs
from the repository folder before you write it down.

## Moving an existing copy of the rules

Some projects have the workflow written out in their own AGENTS.md (sections such as
"Plane work items", "Branches and worktrees", "Running several items at once", "Commit
messages" and "Changes that need no test run"). To move one over:

1. Add the "Workflow settings" section, filled in from what the old text says: the
   owner, the Plane key, the test command, the no-test-run files and the files it calls
   shared.
2. Compare each old section with the plugin's skills. Anything project-specific in it
   (such as a program path or a rule about one folder) stays in AGENTS.md under the
   project's own headings. Tell the owner about any rule that differs from the plugin
   and ask which wins.
3. Remove the old sections only after the owner agrees, in a commit of its own.
