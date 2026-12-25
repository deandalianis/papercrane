---
name: finish-item
description: Use when a work item's work is merged into the integration branch, or is ready to merge, and the item should be moved to Done, its worktree removed and its session handed over, in a project whose AGENTS.md has a "Workflow settings" section.
---

# Finish a work item

`<integration>` below is the integration branch: the "Integration branch" Workflow
setting, or `main` when it is unset.

## Steps

1. Merge your branch (`merge-branch`) if you have not yet. With `Merge train: on` in the
   Workflow settings, the train merges it. Go on only when, after `git fetch origin`,
   `git merge-base --is-ancestor <branch> origin/<integration>` exits 0. Until then your
   status is "Ready", and the item stays In Progress. If the train did merge it but this
   check fails, your branch has newer commits: get them ready as well.
2. Move the item to Done, but only when all of these are true:
   - The work is merged into `<integration>`.
   - All tests pass, unless your branch needs no test run. The run of the train that
     merged it counts.
   - You have checked every point under "Done when".
   - If it changed code, the changes have been reviewed (`review-work`).
3. If the item has a parent heading, look at the heading's other children. If all are
   Done, move the heading to Done too.
4. Comment on what changed, how you checked it, what the review found, what you left
   unfixed and what is left. If Strata wrote code, say which pieces it wrote
   (`delegate-to-strata`, "Record it"). Say if you moved a heading to Done.
5. Remove your worktree (below).
6. Hand over your session to be archived (below).

## Remove your worktree

After the merge, move out of the worktree (`cd` to the repository folder): nothing,
including your own shell or session, may still be working inside it. If your session
cannot move out of it, because it was started inside it, do not remove it: the chat
that started you removes it (`archive-session`).

From the repository folder, with your own worktree folder and branch name:

```
git fetch origin
git worktree remove <worktree-folder>
git branch -u origin/<integration> <branch>
git branch -d <branch>
```

The third command makes `git branch -d` check against `<integration>` on the remote. It refuses
to delete work that is not merged there; do not force it. If you pushed the branch to
the remote, delete it there too. Unless a coordinator started you (it pulls), if the
repository folder is on `<integration>`, check that the incoming files do not clash with its
local changes, then bring it up to date with `git pull --ff-only`. Ask the owner
before discarding any local change.

If Git refuses to remove the worktree, or says it "is not a working tree", or reports
"Permission denied", follow step 3 of `archive-session`: it covers each case, and you
run every command there yourself.

## Hand over the session

A finished item leaves nothing behind: no worktree, no merged branch and no open
session. Your session is finished when its items are Done, none of its questions is
waiting for an answer and it has nothing left to do.

End by saying that you are finished and which worktrees and branches are left. If a
coordinator started you, your status is "Finished KEY-<number>: <what is left, or
nothing left>." (in the next-step box's recap, as coordinate-items "Status lines"
says), with the item's real identifier; it archives you with `archive-session`. If
not, tell the owner, who can archive the session.
