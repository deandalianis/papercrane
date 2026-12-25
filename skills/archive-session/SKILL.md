---
name: archive-session
description: Use when a session you started for a work item is finished (its status says Finished, or its item is Done or Cancelled), or when asked to clean up finished item sessions, their worktrees and branches, in a project whose AGENTS.md has a "Workflow settings" section.
---

# Archive a finished session

`<integration>` below is the integration branch: the "Integration branch" Workflow
setting, or `main` when it is unset.

The chat that started a session archives it and removes what it left, including a
worktree the session could not remove itself. The owner has approved this for a
session that passes every check below. Do it as soon as the session is finished: a
finished session is not kept open "in case".

## Steps

1. Check all of these yourself. The session's report is not enough.
   - The session is finished: not working, and not waiting for an answer
     (`mcp__ccd_session_mgmt__list_sessions` with `linked: true` shows its state; its
     last status says Finished, or its items are Done or Cancelled in Plane).
   - Its items are Done or Cancelled in Plane.
   - For a Done item, its work is in `<integration>`: after `git fetch origin`,
     `git merge-base --is-ancestor <branch> origin/<integration>` exits 0. This also holds
     for a branch that a merge train merged. A branch that is only ready for the train
     is not merged yet.
   - No file would be lost. In each of its worktrees, `git status --short --ignored`
     lists no changed or untracked files, and nothing it lists as ignored (`!!`) is
     worth keeping. Build caches, such as `.godot/` or `node_modules/`, are not.
2. Archive the session (`mcp__ccd_session_mgmt__archive_session`).
3. Remove what it left yourself, from the repository folder. Never hand the owner a
   cleanup command: everything here is yours to run. First see what is really there,
   because a worktree may already be gone:

   ```
   git fetch origin
   git worktree prune
   git worktree list --porcelain
   ```

   Then, for each worktree folder of the item:
   - **Listed by Git:** `git worktree remove <worktree-folder>`. If Git refuses because
     of untracked or changed files, or because the worktree is locked, and step 1
     found nothing worth keeping, run `git worktree remove --force <worktree-folder>`
     (twice `--force` for a locked one).
   - **Not listed, and the folder is gone:** nothing to do.
   - **Not listed, but the folder is still there:** Git already forgot it (this
     happens when removing it reported "Permission denied"). If it is empty or holds
     only build caches, delete the folder (`Remove-Item -Recurse <folder>` or
     `rm -r <folder>`). If it holds anything else, leave it and tell the owner what is
     in it.

   Then remove the item's branches:

   ```
   git branch -u origin/<integration> <branch>
   git branch -d <branch>
   ```

   and delete the branch on the remote too if it was pushed there
   (`git push origin --delete <branch>`). If a branch is already gone, carry on.
4. If the repository folder is on `<integration>`, check that the incoming files do not clash
   with its local changes, then run `git pull --ff-only`. Ask the owner before
   discarding any local change.

## A Cancelled item

With `Merge train: on` in the Workflow settings, first run `train_state.py withdraw
KEY-12`, so that no train takes the branch along.

A Cancelled item's branch is not merged, so `git branch -d` refuses it. Before
deleting it, comment on the item with the branch's unmerged commits
(`git log --oneline origin/<integration>..<branch>`) and their last commit id, so the work can
be found again. Then remove its worktree as step 3 says and delete the branch with
`git branch -D <branch>`. The workflow's hook allows force-deleting item branches
(`<key>-<number>-...`) only; ask the owner about any other branch.

If a check in step 1 fails, or something would lose files that look worth keeping,
leave it as it is and tell the owner in one line what is left and why.

If your tool cannot archive sessions, tell the owner which session to archive; still
remove the worktree and branches yourself once the session is no longer working.
