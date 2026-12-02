---
name: adopt-workflow
description: Use when asked to set up a project or repository for the Plane and worktree workflow (dean-agent-workflow), to add it to a new or existing project, or to move a project's own copy of the workflow rules over to the plugin.
---

# Set up a project for the workflow

The workflow switches on in a repository whose AGENTS.md has a "Workflow settings"
section. This skill adds that section, a Plane project and a test command.

Ask the owner before each step that creates something outside the repository (a Plane
project, a GitHub repository) and before committing.

## Steps

1. **Repository.** It must be a Git repository with a `main` branch and an `origin`
   remote that agents can push to. If it has none, ask the owner where it should live.
2. **Plane project.** Ask whether one exists. If not, and the owner agrees, create it
   (`mcp__plane__project`) with a short upper-case identifier, such as `PAPERPLANE`.
   Make sure it has exactly these states: Backlog, Todo, In Progress, Blocked, Done,
   Cancelled (`mcp__plane__state`). Add Blocked if it is missing.
3. **Test command.** Find how the project runs its tests. The workflow needs one
   command, run from the repository folder, that exits 0 when all tests pass, 1 when a
   test fails or none ran, and 2 when the tests could not be started. If the project's
   own command does not, ask whether to add a small runner script (for example
   `tools/run_tests.py`) that wraps it and gives those codes.
4. **AGENTS.md.** Create it if it is missing, and make `CLAUDE.md` contain the single
   line `@AGENTS.md`. Add the section from
   [workflow-section.md](workflow-section.md) near the top, filled in. Keep everything
   project-specific (folder layout, code conventions, how the code is built) in
   AGENTS.md as before.
5. **Line endings.** If `.gitattributes` does not set them, ask whether to add
   `* text=auto eol=lf`.
6. **Commit.** Commit subjects need a work item. Ask the owner which item covers the
   setup, or whether to create one, then commit as `[KEY-<number>] Set up the agent
   workflow`.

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
