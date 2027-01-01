---
name: pick-up-item
description: Use when asked to work on a Plane work item (such as "do KEY-12" or "pick up the next item"), or to resume one whose session stopped, in a project whose AGENTS.md has a "Workflow settings" section, before reading code or making a worktree.
---

# Pick up a work item

`<integration>` below is the integration branch: the "Integration branch" Workflow
setting, or `main` when it is unset.

Take only the item you were asked to do. The project's AGENTS.md has a "Workflow
settings" section: the Plane project key, the owner and the test command come from
there. "The owner" below is the person it names. When this skill says to ask, ask the
owner.

## Steps

1. Find the item in Plane (the `mcp__plane__workitem` tool, by its identifier such as
   `KEY-12`). Read its description, its "Done when" list and all its comments.
2. Check that it is in Backlog or Todo. If its description has a "Blocked by" line,
   check that every item on it is Done. If the item is already In Progress or
   Blocked, see "Resume an item" below. If the project or the item is paused (the
   rules at session start say so, or `pause_state.py status --item KEY-12`), do not
   start it: say so and wait (`pause-work`). The same holds for an item that is not in
   progress yet while the project is finishing up, unless it repairs the integration branch.
   If any other check fails, stop and ask.
3. Read its **Difficulty** line, or rate it as
   [model-and-effort.md](../coordinate-items/model-and-effort.md) says if it has none.
   If you know the model and effort you run on and the "Item session" row asks for
   more, tell the owner before you go on.
4. Move it to In Progress.
5. Make your worktree (below).
6. Comment on the item with your branch, your worktree folder and the files you
   expect to change. Write for a reader who has not seen your session.

## Make your worktree

Every item has its own branch and worktree, even if you seem to be alone, because
other agents work in the same repository at the same time.

- If your tool already started you in a separate worktree for this item, use it, but
  first rebase it on `origin/<integration>` (`git fetch origin`, `git rebase origin/<integration>`) so
  it starts from the latest `<integration>`.
- Otherwise, from the repository folder, make one from the latest `<integration>`, outside the
  repository folder. Use the Plane key in lower case and the item number:

  ```
  git fetch origin
  git worktree add -b <key>-<number>-<short-name> ../<repo-folder>-<number> origin/<integration>
  ```

  Then work only inside that folder: run commands there (`cd` into it, or
  `git -C <folder>`), and give file tools its paths.
- If the folder or a branch for your item already exists and the item's comments do
  not name it as this item's, another agent may have it. Stop and ask.
- Keep the repository folder itself on `<integration>` and do not work in it. If it is on
  another branch or has changes you did not make, leave it as it is.
- Do not use `git stash`: all worktrees share one stash.

## Resume an item

An item In Progress or Blocked whose session stopped, crashed or was archived can be
picked up again when you were asked to do that item:

1. Its comments name its branch and worktree. Check that no live session works on it
   (ask the owner, or the coordinator's table, if you cannot tell).
2. If the worktree still exists, work in it. If only the branch exists, make the
   worktree again from that branch: `git worktree add ../<repo-folder>-<number>
   <branch>`.
3. If its last comment starts with "Paused:", go on only if `pause_state.py status
   --item KEY-12` says it is not paused; its stopping point is in that comment.
4. Comment that you resumed it, then carry on from where the comments leave off. A
   Blocked item moves back to In Progress only when what it needed is there.

## Asking the owner

The owner answers questions with a click, not by reading an essay.

- Ask with your tool's question tool (`AskUserQuestion`) whenever you have it: one
  question per decision, two to four options, your pick first with "(Recommended)"
  added, and a one-line description for each option saying what follows from it.
  Use several questions in one call when there are several decisions.
- For a go-ahead at the end of a turn (yes or no), use the app's next-step box if it
  has one (its question and one or two buttons).
- Above the question, write at most three short lines of context: what you found that
  the owner needs in order to choose. Put the rest in a Plane comment, not in chat.
- Only when no question tool is available, write the question as a short numbered
  list of options, your pick first.
- With a coordinator, your status still ends the turn ("Question on KEY-<number>: ..."
  in the box's recap, as coordinate-items "Status lines" says); keep it to a few
  words.

## When you are stuck

Move the item to Blocked and comment on what is needed: an asset, a decision or another
item. When you have it, move the item back to In Progress.

## While you work

- Commit on your own branch whenever you need to, without asking. Every subject starts
  with the item: `[KEY-<number>] <summary>`, the summary written as an instruction
  ("Add", "Fix", "Remove"). Do not mix two items in one commit.
- If no item covers a change you need, create one (`plan-in-plane`) and commit the
  change under it. Say so in a comment on your own item.
- Other items run at the same time. Keep changes to AGENTS.md, README.md and the files
  the "Shared files" setting names small. If your item needs a change that belongs to
  another running item, say so instead of making it.
- You may create work items without asking: for work you found that is out of your
  item's scope, for a follow-up, or for a bug you noticed. Write them as
  `plan-in-plane` says, and list them in your item's comments. Ask before you change
  the description of an item that is not yours.
- If a review finds serious problems, or tests keep failing and you can't explain it, follow "Change
  course" in [model-and-effort.md](../coordinate-items/model-and-effort.md): more effort
  after the first time, a stronger model only after the second. Only then correct the
  item's **Difficulty** line (that line only) and comment on why. Say each step in chat
  (with a coordinator, as a "Rating raised" status).
- If the session rules show Strata delegation as `smart` or `strata-first`, follow
  `delegate-to-strata` before writing code.
- Any agent you start (a helper that searches or reads files, a reviewer) gets the
  model and effort model-and-effort.md gives for its role and the item's difficulty.
- If a coordinator started you, end every turn with your status, as
  [coordinate-items](../coordinate-items/SKILL.md) says under "Status lines", and leave
  pulling the repository folder to the coordinator.

When the work is done and the tests pass, use the `review-work` skill, then
`merge-branch` and `finish-item`. With `Merge train: on` in the Workflow settings, the
tests for what you changed are enough here (`merge-branch`, "With a merge train").
