---
name: archive-session
description: Use when a session you started for a work item reports that it is finished, or when asked to clean up finished item sessions, their worktrees and branches, in a project whose AGENTS.md has a "Workflow settings" section.
---

# Archive a finished session

The chat that started a session archives it and removes what it left, including a
worktree the session could not remove itself. The owner has approved this for a
session that passes every check below.

## Steps

1. Check all of these yourself. The session's report is not enough.
   - The session is finished: not working, and no question of it waiting for an
     answer (`mcp__ccd_session_mgmt__list_sessions` with `linked: true` shows its
     state).
   - Its work is merged into `main` (`git log origin/main` has its commits) and its
     items are Done in Plane.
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

   Delete the branch on the remote too if it was pushed there. If removing the worktree
   reports "Permission denied", Git has already deleted its files and forgotten it:
   delete the empty folder once nothing uses it, and carry on.
4. If the repository folder is on `main`, check that the incoming files do not clash
   with its local changes, then run `git pull --ff-only`. Ask the owner before
   discarding any local change.

If a check fails or a command refuses, leave what is left as it is and tell the owner.
Never force it: no `git worktree remove --force` and no `git branch -D`.

If your tool cannot archive sessions, tell the owner what is left.
