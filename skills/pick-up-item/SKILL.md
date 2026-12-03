---
name: pick-up-item
description: Use when asked to work on a Plane work item (such as "do KEY-12" or "pick up the next item") in a project whose AGENTS.md has a "Workflow settings" section, before reading code or making a worktree.
---

# Pick up a work item

Take only the item you were asked to do. The project's AGENTS.md has a "Workflow
settings" section: the Plane project key, the owner and the test command come from
there. "The owner" below is the person it names. When this skill says to ask, ask the
owner.

## Steps

1. Find the item in Plane (the `mcp__plane__workitem` tool, by its identifier such as
   `KEY-12`). Read its description, its "Done when" list and all its comments.
2. Check that it is in Backlog or Todo. If its description has a "Blocked by" line,
   check that every item on it is Done. If either check fails, stop and ask.
   Read its **Difficulty** line (or rate it, as
   [model-and-effort.md](../coordinate-items/model-and-effort.md) says, if it has
   none). If the "Item session" row asks for a stronger model or higher effort than
   you run on, tell the owner before you go on.
3. Move it to In Progress.
4. Make your worktree (below).
5. Comment on the item with your branch, your worktree folder and the files you
   expect to change. Write for a reader who has not seen your session.

## Make your worktree

Every item has its own branch and worktree, even if you seem to be alone, because
other agents work in the same repository at the same time.

- If your tool already started you in a separate worktree for this item, use that one.
- Otherwise, from the repository folder, make one from the latest `main`, outside the
  repository folder. Use the Plane key in lower case and the item number:

  ```
  git fetch origin
  git worktree add -b <key>-<number>-<short-name> ../<repo-folder>-<number> origin/main
  ```

- If the folder or a branch for your item already exists, another agent may have it.
  Stop and ask.
- Keep the repository folder itself on `main` and do not work in it. If it is on
  another branch or has changes you did not make, leave it as it is.
- Do not use `git stash`: all worktrees share one stash.

## When you are stuck

Move the item to Blocked and comment on what is needed: an asset, a decision or another
item. When you have it, move the item back to In Progress.

## While you work

- Commit on your own branch whenever you need to, without asking. Every subject starts
  with the item: `[KEY-<number>] <summary>`, the summary written as an instruction
  ("Add", "Fix", "Remove"). Do not mix two items in one commit.
- If no item covers a change, ask for one before committing it.
- Other items run at the same time. Keep changes to AGENTS.md, README.md and the files
  the "Shared files" setting names small. If your item needs a change that belongs to
  another running item, say so instead of making it.
- Ask before you create work items or edit their descriptions. The one exception is
  the **Difficulty** line: if the item turns out harder than rated, correct it and
  comment on why, so the coordinator can give you a stronger model or more effort.
- Any agent you start (a helper that searches or reads files, a reviewer) gets the
  model and effort model-and-effort.md gives for its role and the item's difficulty.

When the work is done and the tests pass, use the `review-work` skill, then
`merge-branch` and `finish-item`.
