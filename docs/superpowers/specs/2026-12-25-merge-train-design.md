# Merge trains

Status: written on 2026-12-25 while the owner was away. Off by default, so nothing changes until a
project turns it on.

## Why

With several items running, each session rebases, runs all tests and pushes. While one tests,
another pushes, so it rebases and tests again. A merge train tests the finished branches
together, once, and pushes them together.

Paper Plane has worked this way with rules in its own `AGENTS.md`: sessions say "Ready to push",
and one session merges, tests and pushes. This makes it a setting for any project. The rules here
follow the owner's description of it; its `AGENTS.md` could not be read while writing this.

## Not goals

- Changing Paper Plane's own rules. `AGENTS.md` wins over the plugin, and the setting stays unset there.
- More than one train at a time in a project.
- Pull requests.

## Approaches

| Approach | Trade-off | Verdict |
| --- | --- | --- |
| A. A state file, a small tool and one chat that drives the train | Works with or without a coordinator, and survives a crash | **Chosen** |
| B. Statuses in chat only | Less to build, but a restart forgets who was ready | Rejected |
| C. A program that merges, tests and pushes by itself | No tokens, but it can't judge a conflict or find why a stack is red | Rejected |

## How it works

`- Merge train: on` in the Workflow settings turns it on. `hooks/train_state.py` keeps the list of
ready branches and who drives the train in `<git common dir>/dean-agent-workflow/train.json`, next
to `pause.json`. The file says who waits. Git says what is merged.

1. **Ready.** An item session finishes as before, but runs only the tests for what it changed. It
   rebases once, has the code reviewed, comments on the item and runs `train_state.py ready`. The
   tool records the exact commit and refuses a branch with uncommitted files, in a rebase, or not based on the
   integration branch it last fetched. A later commit makes the branch not ready again.
2. **Who drives.** A coordinator starts a train session when something is ready and no train runs. Without
   a coordinator, the session that just got ready drives it itself. `train_state.py start`
   lets only one chat drive. Whoever finds it taken ends its turn; the running train looks again before it stops.
3. **Stack.** In a worktree of its own (`../<repo>-train`, on no branch), the driver starts from
   the newest integration branch and merges each ready commit with `--no-ff`.
4. **Test.** The full test command runs once, with `BUILDQ_FRESH=1 BUILDQ_FIRST=1` where buildq is installed.
5. **Push.** Green: push to the integration branch, never forced. Then `train_state.py end`
   sorts out what is merged and frees the train.

## Decisions

- **Merge commits, not rebased copies.** A rebased branch gets new commit ids, so
  `git merge-base --is-ancestor <branch>` and `git branch -d` would say it isn't merged. With merges the
  checks in `finish-item` and `archive-session` stay as they are. The price is a merge commit per item,
  with the item in its subject.
- **Conflicts.** The driver leaves the branch out and does not solve it. The item's session knows
  the code; it rebases after the push and gets ready again.
- **Two branches that change the same file** merge without a conflict and can still be wrong, so a
  fresh agent reviews those files, as after a rebase today.
- **Red stack.** Halve the stack: test the first half. Green is pushed right away, red is halved again. The last
  branch whose arrival turns it red is taken out and goes back to its session. A suspect that is clear from the failed
  tests is tried first. If no branch touches the failed test, one second run is allowed; if that is
  green, the test is flaky and gets its own item.
- **`.md`-only branches** still go in at once through `merge-branch`, without tests. If one lands while a train
  tests, its push is refused; the driver stacks again and keeps the result, as `merge-branch` allows today.
- **Pause.** While the project is paused, `start` is refused. A driver stops before its next step and never
  pushes after a pause. A paused item is left out of the next train. Nothing is lost, because a stack can always be built again.
- **Crash.** The ready list is on disk and the stack is thrown away. A new driver takes over with
  `start --take-over` after checking that the old chat is gone. Branches that were pushed before
  the crash are recognised by Git.
- **Finished items.** The item's session finishes it when it hears that the branch is merged. If that
  session is gone, the driver or coordinator does, from the comment the item got when it became ready.

## Checks

Tests cover the settings, the state tool on real repositories, and that the session-start rules of a project
without the setting are the same as before. A train with real agents has not been run.
