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

The train tool keeps the list of ready branches and does the push. The rules at session
start show its full path. Run it from the repository folder or any worktree:

```
python "<plugin>/hooks/train_state.py" status [KEY-12]
python "<plugin>/hooks/train_state.py" ready | withdraw [KEY-12]
python "<plugin>/hooks/train_state.py" start [--session <your session id>] [--take-over <train>] [--anyway]
python "<plugin>/hooks/train_state.py" out KEY-13 --why "<what went wrong>" --train <train>
python "<plugin>/hooks/train_state.py" --cwd ../<repo-folder>-train push <commit> --tested <commit> --train <train>
python "<plugin>/hooks/train_state.py" end --train <train> [--blocked-by KEY-20]
```

`<train>` is the id that `start` gives you. If the tool says that another chat took over,
stop at once and change nothing in the train's worktree.

## Who drives

One chat at a time.

- With a coordinator, it starts a train session (`coordinate-items`, "The merge train").
  Item sessions never drive.
- Without one, the item session that finds no train running after `ready` drives it. The
  owner can also ask any chat to run it.

You change no item's code. You merge, test, push and say what happened.

## Steps

Your shell may not stay in a folder outside your own, so every Git command below names the
train's worktree with `-C`. Run them from the repository folder.

1. **Take the train** with `train_state.py start --session <your session id>`. It gives the
   train's id and lists the branches to stack, each with the exact commit to merge, and
   the files that need a review (step 4). It may also print:
   - "Merged:" or "Left out:" lines, from a train that died. Do step 7 for each of them now.
   - A branch that must run `ready` again. Tell its session.
   - Why no train can start. Tell the owner if something has to be changed or repaired.

   If no train was started, end your turn after that.
2. **Clear the train's worktree**, `../<repo-folder>-train`. It is on no branch and stays for
   the next train. If it is missing, make it, and set it up as AGENTS.md says for a new
   worktree (such as installing packages):

   ```
   git worktree prune
   git worktree add --detach ../<repo-folder>-train origin/<integration>
   ```

   If it is there, clear what an earlier train left. The first command fails when no
   merge was going on, which is fine:

   ```
   git -C ../<repo-folder>-train merge --abort
   git -C ../<repo-folder>-train reset --hard
   git -C ../<repo-folder>-train clean -fd
   git -C ../<repo-folder>-train checkout --detach origin/<integration>
   ```

   If another one fails (a leftover lock or rebase), remove the worktree and make it again:
   `git worktree remove --force ../<repo-folder>-train`.
3. **Stack.** For each branch, in the order given:

   ```
   git -C ../<repo-folder>-train merge --no-ff -m "[KEY-12] Merge <branch>" <commit>
   ```

   On a conflict, note the files, undo the merge, take the branch out and go on with the
   next. Never solve a conflict here:

   ```
   git -C ../<repo-folder>-train merge --abort
   python "<plugin>/hooks/train_state.py" out KEY-13 --why "conflict with KEY-12 in <files>" --train <train>
   ```

   Then note the commit you are about to test:

   ```
   git -C ../<repo-folder>-train rev-parse HEAD
   ```

4. **Review what overlaps.** `start` named the files that were changed on more than one side.
   Have a fresh agent review the merged result of those files while the tests run
   (`review-work`, "Review after a rebase"). A serious finding counts as a failed test of
   the later branch.
5. **Test.** Run the "Test command" setting in the train's worktree, in one command with
   the `cd`: `cd ../<repo-folder>-train && <test command>`. If the session rules say this
   computer has papercrane, put `PAPERCRANE_FRESH=1 PAPERCRANE_FIRST=1` in front of the test command,
   here and in every other full run of the train. If a branch changed which packages are
   needed, install them first. If a failure looks like old build output, delete that with
   `git -C ../<repo-folder>-train clean -fdX` and test again.
   - Exit code 75: not finished. Run the wait command it prints.
   - Exit code 2: the tests could not start. Fix the cause and run them again. If
     `<integration>` alone starts fine, a branch broke it: see "When the stack is red".
   - Exit code 1: see "When the stack is red".
6. **Push** the commit that passed all tests, never another one:

   ```
   python "<plugin>/hooks/train_state.py" --cwd ../<repo-folder>-train push <commit> --tested <commit> --train <train>
   ```

   Never push with Git yourself. The tool refuses when work was paused or a branch was
   withdrawn in the meantime, and says what to do. Exit code 3 means that `<integration>`
   moved: do steps 2 and 3 again with the same branches, then push the new commit with
   the old one as `--tested`. That works if only files that need no test run differ.
   Otherwise the tool says so. Then test the new commit in full before you name it as tested.
7. **End** with `train_state.py end --train <train>`, and only now tell the sessions
   (`mcp__ccd_session_mgmt__send_message`):
   - For each "Merged:" line: "KEY-12 is merged into `<integration>`. Finish it with
     finish-item." If that session is gone, finish the item yourself with `finish-item`,
     from its "Ready to merge:" comment.
   - For each "Left out:" line: what went wrong, and that it should rebase, fix it, have
     the fix reviewed and run `ready` again. Comment the same on the item.

   If you cannot message sessions, tell the owner which ones to continue.
8. **Look again.** If `end` says that a train can start, go to step 1. Otherwise, unless a
   coordinator started you, bring the repository folder up to date as `merge-branch`
   says. End with one sentence: "Train finished: KEY-12 and KEY-14 merged, KEY-13 left
   out (test_wash fails)." If your own item was in it, now finish it.

## When the stack is red

Find the branch that broke it. Every stack you push has passed the full tests as it is.

1. **Is it `<integration>` itself?** Clear the worktree (step 2) and run only the failed
   tests there, or all if they can't be run alone. A test that does not exist there says
   nothing: it came with a branch. If they fail without any branch:
   - No fix is on its way: create a fix item (`plan-in-plane`), tell the owner, and run
     `end --train <train> --blocked-by <fix item>`. Until it is merged, trains take only
     its branch. With several fix items, they go in together.
   - This train carries the fix: it is not complete yet, also when these are other tests
     that the first failure had hidden. Make no second fix item. Take it out, as step 6
     says, and have its session repair these too.

   If `<integration>` was repaired in another way, or the fix item was cancelled,
   `start --anyway` lifts the block.
2. **Is the test flaky?** Only if no branch touches the failed tests or the code they test,
   run the same stack once more. If it passes, create an item for the flaky test, say so,
   and push. If it fails again, go on.
3. **One branch left:** it is that one. Go to 6.
4. **A clear suspect:** if the failed tests plainly belong to what one branch changed, stack
   the others without it and test. If that is green, push it, and that branch is the one.
5. **Otherwise halve.** Stack the first half and test it.
   - Red: halve it again.
   - Green: push it. The other half on top of it is the stack that was red before, so don't
     test it again. Halve that part.

   The branch whose arrival turns a green stack red is the one, even if it is only wrong
   together with another.
6. **Take it out** with `out KEY-13 --why "<failed tests>, log: <command>" --train
   <train>`. If some of the other branches are not pushed yet, stack them and go on at
   step 5 of "Steps".

## Pausing

While the project is paused, `start` and `push` are refused. If the owner pauses while you
drive, a running test may end. Then run `end` and say what you had tested. The branches
stay ready, and the next train builds the stack again. If only one item is paused, or
withdrawn, stack again without it and test.

## After a crash

`status` shows a train that nobody drives any more. Check that its session is really gone
(`mcp__ccd_session_mgmt__list_sessions`, or ask the owner), then use
`start --take-over <train>` with the id that `status` shows. Never go on with a half-built
stack: step 2 throws it away. Branches that were already pushed show up as "Merged:",
because the tool asks Git.
