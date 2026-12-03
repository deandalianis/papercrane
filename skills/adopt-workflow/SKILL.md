---
name: adopt-workflow
description: Use when asked to set up a project for the dean workflow, dean-agent-workflow, the agent workflow, or the Plane and worktree workflow ("set this up for dean workflow", "use the dean workflow here", "adopt the workflow"), in a new, empty or existing project or repository, or to move a project's own copy of the workflow rules over to the plugin.
---

# Set up a project for the workflow

The workflow switches on in a repository whose AGENTS.md has a "Workflow settings"
section. This skill adds that section, a Plane project and a test command, in a
project that already has code or in a new, empty folder.

## Before you start

Look first, then ask, all at once and only what you could not find out yourself:

- Is the folder a Git repository? Does it have a `main` branch and an `origin`
  remote? Is there code, and in which language?
- Does AGENTS.md (or CLAUDE.md) exist, and does it already have a "Workflow settings"
  section or an old copy of the workflow rules? (For the latter, see
  "Moving an existing copy of the rules".)
- How are tests run? Look at the build files (`package.json`, `pyproject.toml`,
  `*.csproj`, `Cargo.toml`, `project.godot` and the like) and the CI files.
- Which Plane projects exist (`mcp__plane__project` list)? Is one an obvious match?

Then ask the owner only what is still open, with the question tool
(`AskUserQuestion`, several questions in one call, your suggestion first as
"(Recommended)"; see "Asking the owner" in `pick-up-item`): the owner's name, which Plane project (or a new one, with a suggested
identifier), where the repository should live if it has no remote, and the test
command if you could not settle it. If a section already exists, say so and ask
whether to check it and fill gaps rather than start again.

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
   a short "Project" section with what you know.
5. **Line endings.** If `.gitattributes` does not set them, add
   `* text=auto eol=lf` (say so; skip it if the project clearly needs CRLF files).
6. **Setup item.** Create a work item "Set up the agent workflow" (`plan-in-plane`),
   rated easy, and move it to In Progress.
7. **Commit and push.** Commit as `[KEY-<number>] Set up the agent workflow` and push
   to `main`. In a new repository this is the first commit. Then move the setup item
   to Done with a comment on what was set up.
8. **Report.** Tell the owner what you set up, what you chose yourself (so they can
   change it) and that new sessions in this project now show the workflow's rules.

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
