---
name: merge-train
description: Use when finished branches are ready to be merged together ("run the train", "merge what is ready"), when a coordinator started you to drive the merge train, when your own branch just became ready and no train is running, or when a train stopped halfway, in a project whose AGENTS.md has "Merge train: on" in its "Workflow settings" section.
---

# Drive the merge train

`<integration>` below is the integration branch: the "Integration branch" Workflow
setting, or `main` when it is unset.

A train merges all ready branches onto the newest `<integration>`, runs all tests once and
pushes when they pass. Use this only when the Workflow settings say `Merge train: on`.
Where AGENTS.md has train rules of its own, follow AGENTS.md. How a branch gets ready is
in `merge-branch`, "With a merge train".

The list of ready branches is kept by the train tool, whose full path the rules at
session start show. Run it from the repository folder or any worktree:

```
python "<plugin>/hooks/train_state.py" status [KEY-12]
python "<plugin>/hooks/train_state.py" ready | withdraw [KEY-12]
python "<plugin>/hooks/train_state.py" start [--session <your session id>] [--take-over]
python "<plugin>/hooks/train_state.py" out KEY-13 --why "<what went wrong>"
python "<plugin>/hooks/train_state.py" end
```

## Who drives

One chat at a time.

- With a coordinator, it starts a train session (`coordinate-items`, "The merge train").
  Item sessions never drive.
- Without one, the item session that finds no train running after `ready` drives it. The
  owner can also ask any chat to run it.

You change no item's code. You merge, test, push and say what happened.

## Steps

1. **Take the train.** `git fetch origin`, then `train_state.py start`. If it says that a
   train is running, that nothing is ready or that the project is paused, end your turn.
   Otherwise it lists the branches to stack, each with the exact commit to merge.
2. **Go to the train's worktree**, `../<repo-folder>-train`. It is on no branch and stays
   for the next train. If it is missing, make it from the repository folder, and set it
   up as AGENTS.md says for a new worktree (such as installing packages):

   ```
   git worktree add --detach ../<repo-folder>-train origin/<integration>
   ```

   If it is there, clear what an earlier train left. Check with
   `git rev-parse --show-toplevel` that you are in it first:

   ```
   git merge --abort
   git reset --hard
   git clean -fd
   git checkout --detach origin/<integration>
   ```

   The first command fails when no merge was going on, which is fine.
3. **Stack.** For each branch, in the order given:

   ```
   git merge --no-ff -m "[KEY-12] Merge <branch>" <commit>
   ```

   On a conflict, run `git merge --abort`, note the files, take the branch out
   (`train_state.py out KEY-12 --why "conflict with KEY-11 in <files>"`), tell its session
   and go on with the next. Never solve a conflict here.
4. **Review what overlaps.** List each branch's files with
   `git diff --name-only --no-renames origin/<integration>...<commit>`. If two branches in
   the stack changed the same file, other than a no-test-run file, have a fresh agent
   review the merged result of those files while the tests run (`review-work`, "Review
   after a rebase"). A serious finding counts as a failed test of the later branch.
5. **Test.** Run the "Test command" setting in the train's worktree. If the session rules
   say this computer has buildq, put `BUILDQ_FRESH=1 BUILDQ_FIRST=1` in front. Exit code
   75 means it is not finished: run the wait command it prints. Exit code 2 means the
   tests could not start: fix the cause and run them again. It says nothing about the
   branches. Exit code 1: see "When the stack is red".
6. **Push**, only the exact stack that passed:

   ```
   git push origin HEAD:<integration>
   ```

   If the push is rejected, `<integration>` moved. Never force it. Run `git fetch origin`
   and `git diff --name-only --no-renames HEAD...origin/<integration>`, go back to step 2
   and stack the same branches again. If every file in that list is a no-test-run file,
   the test run still counts and you push at once. Otherwise test again.
7. **End.** `git fetch origin`, then `train_state.py end`. It says from Git which items are
   merged. Tell each one's session (`mcp__ccd_session_mgmt__send_message`): "KEY-12 is
   merged into `<integration>`. Finish it with finish-item." If that session is gone,
   finish the item yourself with `finish-item`, from its "Ready to merge:" comment. If you
   cannot message sessions, tell the owner which ones to continue.
8. **Look again.** If `end` says that more branches are ready, go to step 1. Otherwise, unless
   a coordinator started you, bring the repository folder up to date as `merge-branch`
   says. End with one sentence: "Train finished: KEY-12 and KEY-14 merged, KEY-13 left
   out (test_wash fails)." If your own item was in it, now finish it.

## When the stack is red

Find the branch that broke it. Never push a stack that has not passed as it is.

1. Read which tests failed. If the stack has one branch, run the failed tests on
   `origin/<integration>` alone. If they fail there too, no branch is to blame: create a
   fix item (`plan-in-plane`), tell the owner and end the train. Otherwise it is that
   branch.
2. If the failed tests clearly belong to what one branch changed, stack the others
   without it and test. Green: push them, and that branch is the one.
3. Otherwise halve. Stack only the first half and run all tests. If it is green, push it
   and go on with the second half on top. If it is red, halve it again. The branch
   whose arrival turns a green stack red is the one, even if it is only wrong together
   with another.
4. Take it out (`train_state.py out KEY-13 --why "<failed tests>, log: <command>"`), comment
   on the item with the same, and tell its session. That session rebases after your
   push, fixes it, has the fix reviewed and gets ready again. If the session is gone,
   tell the owner or the coordinator.
5. Only if no branch touches the failed tests or the code they test, run the same
   stack once more. If it passes, the test is flaky: create an item for it
   (`plan-in-plane`), say so, and push. If it fails again, halve.

## Pausing

While the project is paused, `start` is refused. If the owner pauses while you drive, stop
before your next step: a running test may end, but push nothing afterwards. Run
`train_state.py end` and say what you had tested. The branches stay ready, and the next
train builds the stack again. A paused item is left out until it is resumed.

## After a crash

`status` shows a train that nobody drives any more. Check that its session is really gone
(`mcp__ccd_session_mgmt__list_sessions`, or ask the owner), then use
`start --take-over`. Never go on with a half-built stack: step 2 throws it away.
Branches that were already pushed show up as merged, because the tool asks Git.
