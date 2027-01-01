---
name: delegate-to-strata
description: Use when the session rules say Strata delegation is smart or strata-first, after pick-up-item and before writing code for a work item, in a project whose AGENTS.md has a "Workflow settings" section.
---

# Delegate coding to Strata

Strata is a local model on the owner's computer. It costs no Claude tokens but is
weaker than Claude. You stay in charge of the item: Plane, the worktree, the brief,
checking, review, commits and the merge are yours. Strata only writes code.

The goal is to spend fewer Claude tokens without lowering quality. A brief that fails
twice costs more than doing the work yourself, so send Strata only work it is likely
to get right.

## When to delegate

The "Strata delegation" setting in AGENTS.md decides (the session rules show it):

| Setting | What you do |
| --- | --- |
| `off` | Do not use this skill. |
| `smart` | Judge each item and each piece of it; send Strata what it is likely to get right. |
| `strata-first` | Send the coding of every easy or medium item to Strata. Keep hard items, but you may still send Strata their clear-cut pieces. |

A good Strata piece has all of these:

- a clear spec: what to change and how it should behave;
- a known place in the code: you can name the files to read and change;
- a test that shows when it is done.

Keep these yourself: design choices, bugs whose cause is unknown, and changes that
tests cannot show correct (concurrency, security, persistence, migrations).

## Split the work

- When an item is too big or too vague for one brief, split its coding into pieces,
  each with its own files and test, and run them one after another.
- For a hard item, make the design decisions first; the parts that are clear-cut
  after that can go to Strata.
- Keep each brief, with the files Strata must read, well under the model's context
  (the `context` that `check` reports).

## Write a brief

Write the brief to a file outside the worktree (for example in your scratchpad), in
plain words:

- the task, and the piece's own "Done when" points;
- the files to read and the files to change;
- the test command, and that the tests must pass;
- which of the commands it may run (below) to use, such as formatting or regenerating
  data, and when; ask it for nothing else that needs a command;
- what you found when you looked into it, including any web research (Strata cannot
  search the web: search yourself and put the findings in the brief);
- the domains it may fetch pages from, if any.

Every brief ends with the commands Strata may run and the standing worker
rules: read before editing, keep edits small, leave the tests alone unless told,
never commit, stop when the tests pass, and end with a short summary. Do not repeat
them; add a rule to the brief only when the piece needs something else.

## Run Strata

Agents run as jobs in the queue: one at a time, with a live log and a stop button on its
status page. The program's full path is in the session rules.

```
"<papercrane>" agent check
"<papercrane>" agent run --worktree <worktree> --brief <file> --test "<test command>" [--allow "<command>"]... [--effort low|medium|high] [--fetch <domain>]...
```

- The agent may run only the test command, `git status`, `git diff` and each `--allow`
  command, from the worktree folder. Pass every command the "Strata commands" setting
  lists (the session rules show them), so it can format, lint or regenerate files itself;
  leave out one the piece must not run. A command runs exactly as written, unless it ends
  in `:*`, which lets the agent add arguments. The list is added to the end of the brief.
  If the project has no "Strata commands" setting, ask the brief for no command but the
  test command, and tell the owner that `adopt-workflow` can fill the setting in.
- The agent cannot make worktrees, commit or run any other git command: those stay yours.
- Pass `--effort` for how much it should think, by the piece, not the item: `low` for a
  mechanical change (a rename, a text or data change, code you spelled out in the brief),
  `medium` (the default) for ordinary code, `high` for a piece with tricky logic, and for
  the retry after a failure. More effort costs time, not Claude tokens.
- Run `check` first. A run has no time limit, may wait for another agent and can take
  long, so start `run` in the background (`run_in_background`) and wait for it to finish.
  Pass `--minutes N` only when the owner asks for a limit.
- Its tests and builds go through the queue by themselves, also while the queue is paused.
- The last line it prints is one JSON object: `status`, `summary`, `changed_files`,
  `seconds`, `turns`, `denied_tools`.
- `unavailable` (Strata, the CLI or the queue is not there): do the piece yourself and say
  so in chat. `stopped` (somebody cancelled it): don't start it again; look at what it
  left with `git diff` and go on yourself.

## Check the result

- Read the diff (`git diff`, and new files). `changed_files` lists every file the run
  changed, also those git ignores (such as `.env` or build output), which `git diff`
  does not show: look at those too. Revert changes outside the piece.
- `denied_tools` shows what Strata tried and was refused. Repeated refusals mean the
  brief is missing something.
- Run the test command yourself. Strata's word that the tests pass is not enough.
- Run the project's format and lint checks yourself too, even when Strata ran them.
- Then go on as usual: commit, and `review-work` before merging.

## When a piece fails

A piece fails when its status is `failed` or `timeout`, the tests fail, or the diff
is wrong.

- First failure: run it once more, with what went wrong added to the brief and
  `--effort high`.
- Second failure: do that piece yourself and go on with the rest.
- If pieces keep failing on one item, do the rest yourself and note it.

## Record it

In the finishing comment (`finish-item`), list which pieces Strata wrote, which
failed and why, and which you did. Over time these comments show where Strata does
well.
