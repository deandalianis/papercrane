---
name: review-work
description: Use when a work item's code changes are written and its tests pass, before merging, or after a rebase that needs another review, in a project whose AGENTS.md has a "Workflow settings" section.
---

# Review the work

`<integration>` below is the integration branch: the "Integration branch" Workflow
setting, or `main` when it is unset.

An item that changes code or data is reviewed before it is merged. Only a branch that
changes nothing but documentation (`.md` files) needs no review.

## Steps

1. Start a fresh agent that did not write the code (the Agent tool). Give it:
   - the changes: the branch name and worktree folder, or the diff
     (`git diff origin/<integration>...HEAD`);
   - the item's "Done when" list;
   - any design note the item links to;
   - the path of the project's AGENTS.md;
   - if the session rules say this computer has papercrane: that any test it runs needs
     `PAPERCRANE_FRESH=1` in front, so that it gets a run of its own and not your last pass.

   Do not give it your own view of the code. You want a reading that is not anchored
   on yours.

   Start it with the model and effort that fit the item's **Difficulty** line, from
   the "Code reviewer" row of
   [model-and-effort.md](../coordinate-items/model-and-effort.md). Changes to money, sign-in,
   rights or private data get the reviewer for a hard item. Never pick a weaker reviewer
   than that to save tokens.
2. Ask it to look for bugs, missed "Done when" points and broken rules from AGENTS.md,
   and to rank what it finds by how serious it is.
3. Fix the serious findings, then run all tests again (the "Test command" setting,
   with `PAPERCRANE_FRESH=1` in front if this computer has papercrane). With `Merge train: on` in
   the Workflow settings, run only the tests for what you changed; the train runs them
   all.
   If it found serious problems in an item rated easy or medium, have the fixes reviewed
   again. That was a failed round: the first asks for more effort, the second for the model
   of a hard item ("Change course" in model-and-effort.md).
4. If you cannot fix a serious finding, do not merge. Move the item to Blocked and
   comment on the finding.
5. Remember what the review found and what you left unfixed: the finishing comment
   must say so.

If you cannot start a separate agent, review the changes yourself and say so in the
finishing comment.

## Review after a rebase

When `merge-branch` sends you here after a rebase, review only the conflicts you
resolved by hand and the files that both `<integration>` and your branch changed, with a
reviewer from the "Review after a rebase" row of model-and-effort.md. Fix serious
findings, run all tests again (with `Merge train: on`, only those for what you changed)
and commit.
