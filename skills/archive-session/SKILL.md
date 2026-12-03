---
name: archive-session
description: Use when a session you started for a work item is finished (its status line says FINISHED, or its item is Done or Cancelled), or when asked to clean up finished item sessions, their worktrees and branches, in a project whose AGENTS.md has a "Workflow settings" section.
---

# Archive a finished session

The chat that started a session archives it and removes what it left, including a
worktree the session could not remove itself. The owner has approved this for a
session that passes every check below. Do it as soon as the session is finished: a
finished session is not kept open "in case".

## Steps

1. Check all of these yourself. The session's report is not enough.
   - The session is finished: not working, and not waiting for an answer
     (`mcp__ccd_session_mgmt__list_sessions` with `linked: true` shows its state; its
     last status line says FINISHED, or its items are Done or Cancelled in Plane).
   - Its items are Done or Cancelled in Plane.
   - For a Done item, its work is in `main`: after `git fetch origin`,
     `git merge-base --is-ancestor <branch> origin/main` exits 0.
   - No file would be lost. In each of its worktrees, `git status --short --ignored`
     lists no changed or untracked files, and nothing it lists as ignored (`!!`) is
     worth keeping. Build caches, such as `.godot/` or `node_modules/`, are not.
2. Archive the session (`mcp__ccd_session_mgmt__archive_session`).
3. Remove the worktrees and merged branches that are left, from the repository folder:

   ```
   git fetch origin
   git worktree remove <worktree-folder>
   git branch -u origin/main <branch>
   git branch -d <branch>
   ```

   Delete the branch on the remote too if it was pushed there
   (`git push origin --delete <branch>`). If a worktree is already gone ("is not a
   working tree"), run `git worktree prune` and carry on. If removing it reports
   "Permission denied", Git has already deleted its files and forgotten it: delete the
   empty folder once nothing uses it, and carry on.
4. If the repository folder is on `main`, check that the incoming files do not clash
   with its local changes, then run `git pull --ff-only`. Ask the owner before
   discarding any local change.

## A Cancelled item

A Cancelled item's branch is not merged, so `git branch -d` refuses it, and the
workflow's hook refuses `git branch -D` and `git worktree remove --force`. Archive the
session, then tell the owner which worktree and branch are left, what unmerged commits
the branch has (`git log --oneline origin/main..<branch>`) and the commands that
remove them, for the owner to run:

```
git worktree remove --force <worktree-folder>
git branch -D <branch>
```

If a check fails or a command refuses, leave what is left as it is and tell the owner.
Never force it yourself.

If your tool cannot archive sessions, tell the owner what is left.
