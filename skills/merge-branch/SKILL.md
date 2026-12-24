---
name: merge-branch
description: Use when a work item's branch is ready to go into the integration branch (tests pass, "Done when" met, code reviewed), when a push to the integration branch is rejected, or when rebasing an item branch, in a project whose AGENTS.md has a "Workflow settings" section.
---

# Merge your branch

`<integration>` below is the integration branch: the "Integration branch" Workflow
setting, or `main` when it is unset.

Merge on your own, without asking, when all tests pass or your branch needs no test
run, every "Done when" point is met and any code changes have been reviewed
(`review-work`). There are no pull requests: you rebase on `<integration>` and push to it.
When `<integration>` is not `main`, never push to `main`: the owner alone merges
`<integration>` into it, and the git hook refuses such a push.

## Steps

1. Commit your work.
2. Get the latest `<integration>`, list the files changed on each side and rebase:

   ```
   git fetch origin
   git diff --name-only --no-renames HEAD...origin/<integration>
   git diff --name-only --no-renames origin/<integration>...HEAD
   git rebase origin/<integration>
   ```

   The first list is what the new commits on `<integration>` change. The second is what your
   branch changes.
3. If the rebase brought in new commits, run all tests (the "Test command" setting),
   unless your branch needs no test run or your last run still counts (below). If the
   session rules say this computer has buildq, put `BUILDQ_FRESH=1 BUILDQ_FIRST=1` in
   front of the test command, so that it runs for real and ahead of other jobs. Then
   review again (`review-work`, "Review after a rebase") only if one of these is true:
   - You resolved a conflict by hand.
   - A file that is not a `.md` file is in both lists.

   If neither is true, push at once without another review, so that `<integration>` has little
   time to move again.
4. Merge by pushing your branch to `<integration>`:

   ```
   git push origin HEAD:<integration>
   ```

5. If the push is rejected because `<integration>` moved, go back to step 2. Never force a push.

If a rebase conflict has no clear resolution, run `git rebase --abort` and ask the
owner. If a test fails because of another item's change on `<integration>`, do not fix it as
part of yours and do not merge: move your item to Blocked and comment on the failure.

After the push, unless a coordinator started you (it pulls, so that two sessions never
pull in the same folder at once), bring the repository folder up to date: if it is on
`<integration>`, check that the incoming files do not clash with its local changes, then run
`git pull --ff-only` there. Ask the owner before discarding any local change.

If a test fails because of a change already on `<integration>` whose item is Done, create a fix
item for it (`plan-in-plane`), put it in your item's "Blocked by" line and say so, so
that someone owns the fix.

## Changes that need no test run

The "No-test-run files" setting names them, usually `*.md`.

- When every file your branch changes is a no-test-run file, you may merge it and
  finish the item without running the tests. This also holds after a rebase or a review.
- A branch whose last run of all tests passed need not run them again after a rebase
  when every file the new commits on `<integration>` change is a no-test-run file, and every
  file you changed since that run is one too. That run then still counts.
- When the new commits change any other file, including one they delete or rename, run
  all tests again.

The two lists in step 2 show every file that the new commits and your branch change,
including those deleted or renamed. Skipping the tests is safe only while no test or
tool reads a no-test-run file.

## Test runner exit codes

Every project's test command exits with:

| Code | Meaning |
| --- | --- |
| 0 | All tests passed. |
| 1 | A test failed, or no tests ran. |
| 2 | The tests could not be started. |
| 75 | Not finished: the job is still waiting or running in the queue. |

Exit code 2 is not a pass. Fix the cause (often a missing program path) and run again.

Builds and tests go through a queue. If a command ends with "job N is still waiting" or
"still running" (exit code 75), it has not failed. Don't start it again. Run the wait
command it prints.
