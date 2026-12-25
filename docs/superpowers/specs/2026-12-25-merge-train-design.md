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
   lets only one chat drive. Whoever finds it taken checks that the driver is alive and ends its turn; the
   running train looks again before it stops.
3. **Stack.** In a worktree of its own (`../<repo>-train`, on no branch), the driver starts from
   the newest integration branch and merges each ready commit with `--no-ff`.
4. **Test.** The full test command runs once, with `BUILDQ_FRESH=1 BUILDQ_FIRST=1` where buildq is installed.
5. **Push.** Green: `train_state.py push <tested commit>`, never forced. Then `train_state.py end`
   sorts out what is merged, names whom to tell and frees the train.

## Decisions

- **The tool pushes, not the agent.** An agent in the middle of a turn doesn't hear that work was paused or a
  branch withdrawn, and its shell may be in another folder than it thinks. The tool pushes one named commit and
  checks right before: nothing is paused, every branch in it is still wanted, it has no ordinary commits of its own,
  and it is the tested commit or differs from it only in files that need no test run. That a commit was tested is the
  agent's word; the tool only makes it say which one.
- **Each train has an id.** Push, out and end must name it, so a driver that was replaced can't touch the new train.

- **Merge commits, not rebased copies.** A rebased branch gets new commit ids, so
  `git merge-base --is-ancestor <branch>` and `git branch -d` would say it isn't merged. With merges the
  checks in `finish-item` and `archive-session` stay as they are. The price is a merge commit per item,
  with the item in its subject.
- **Conflicts.** The driver leaves the branch out and does not solve it. The item's session knows
  the code; it rebases after the push and gets ready again.
- **Two branches that change the same file** merge without a conflict and can still be wrong. The same goes for
  a branch and an earlier train. `start` names those files, and a fresh agent reviews them, as after a rebase today.
- **Red stack.** First run the failed tests without any branch. If they fail there too, a fix item is made and
  `end --blocked-by` keeps everything else out until it is merged. Several fix items go in together. If no branch touches the failed test, one
  second run is allowed; if that is green, the test is flaky and gets its own item. Otherwise halve: a green half is
  pushed right away, a red one is halved again. The branch whose arrival turns the stack red is taken out and goes back to
  its session. A suspect that is clear from the failed tests is tried first.
- **`.md`-only branches** still go in at once through `merge-branch`, without tests. If one lands while a train
  tests, its push is refused; the driver stacks again and keeps the result if nothing else differs.
- **Pause.** While the project is paused, `start` and `push` are refused. A stack with a paused item can't be
  pushed. Nothing is lost, because a stack can always be built again.
- **Crash.** The ready list is on disk and the stack is thrown away. A new driver takes over with
  `start --take-over <train>` after checking that the old chat is gone. Branches that were pushed before
  the crash are recognised by Git.
- **Finished items.** The item's session finishes it when it hears that the branch is merged. If that
  session is gone, the driver or coordinator does, from the comment the item got when it became ready.

## Checks

Tests cover the settings, the state tool on real repositories, and that the session-start rules of a project
without the setting are the same as before. A train with real agents has not been run.

Known gaps: the tool does not notice a conflict that was solved by hand inside a merge, which the skill forbids. Without
a coordinator, a train whose chat died waits until the next branch gets ready or somebody looks.
