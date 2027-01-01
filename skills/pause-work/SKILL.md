---
name: pause-work
description: Use when the owner says to pause, hold, freeze or stop work for now, or to resume, unpause or carry on with paused work, for the whole project or one work item, in an item's own session or in a coordinator's chat, in a project whose AGENTS.md has a "Workflow settings" section.
---

# Pause and resume work

`<integration>` below is the integration branch: the "Integration branch" Workflow
setting, or `main` when it is unset.

A pause stops work at a safe point and records where it stopped, so that it can be
resumed later by this chat, by a coordinator, or by a new session after a restart.
Pausing changes nothing in Plane except a comment: a paused item stays In Progress.

## Two ways to pause

| The owner picks | What happens | Mode |
| --- | --- | --- |
| **Pause** | Every running item stops at a safe point and keeps its place. Its builds stand still. | `now` |
| **Drain and pause** | Items in progress are finished, reviewed and merged as usual. Nothing new starts. | `finish` |

When the owner says which one ("stop everything now", "let them finish", "drain", "no new
items"), do that. When the owner only says "pause" for a whole project, ask with the question
tool, with these two options and "Pause" first. Neither ends a build or throws work away. One item is always paused with `now`.

The owner can change it at any time: run `pause` again with the other mode, and tell the
running sessions. `resume` ends both.

If the project's builds go through the papercrane queue (`papercrane status` works), a pause of
the whole project with `now` also pauses those: run `papercrane pause --project` in the
repository folder after the pause tool, and `papercrane resume --project` when you resume or
change to `finish`. Running builds then stop where they are and carry on later. Don't do this
with `finish`, because the items still need builds, nor for a single item. Before a restart of
the PC, paused builds would be lost: use `update-workflow`, which lets them finish.

While a project finishes up:

- An item in progress is one with a branch. `git worktree add` is refused for any other item,
  except one that repairs the integration branch.
- The merge train goes on.
- A coordinator starts nothing else than such a repair, also in keep-going mode and when a
  finished item unblocks another. It archives finished sessions as usual. When the last one is finished, it tells the
  owner that everything is finished and paused.
- An item that gets stuck moves to Blocked as usual and doesn't hold up the pause.

To pause all projects at once, for an update or a restart, use `update-workflow`.

## The pause state

The state is kept in one file in the repository's shared Git folder
(`<git common dir>/papercrane/pause.json`), so the repository folder and every
item worktree see the same state, and it is never committed. Change it only with the
pause tool, whose full path the rules at session start show. It is `hooks/pause_state.py`
in the plugin's folder (two folders above this skill's folder). Run it from the
repository folder or any worktree:

```
python "<plugin>/hooks/pause_state.py" status [--item KEY-12] [--json]
python "<plugin>/hooks/pause_state.py" pause [--item KEY-12] [--reason "<why>"] [--by "<who>"] [--keep-going] [--mode now|finish]
python "<plugin>/hooks/pause_state.py" stopped KEY-12 --where "<what is done, what comes next>" [--session <session id>]
python "<plugin>/hooks/pause_state.py" resume [--item KEY-12]
```

While anything is paused, the plugin shows every session in the project what is
paused with each message it gets, and refuses `git worktree add` for paused work, so
no paused item can be started by mistake.

A pause is either of the whole project (no `--item`) or of one item. A project pause
covers every item; resuming the project does not resume an item that was paused on
its own.

## Stopping at a safe point

Whoever is working on a paused item stops like this:

1. Finish the step you are in, up to a point you could leave for days: never in the
   middle of a rebase, a merge, a push or a half-written file. If a step would take
   long, stop before it instead.
2. Commit what is done on your branch (with the usual `[KEY-<number>]` subject), and
   push the branch if you pushed it before. Never push to `<integration>` because of a pause.
3. Record the stopping point:
   `pause_state.py stopped KEY-12 --where "<what is done, what comes next>"`, with
   `--session <your session id>` if you know it.
4. Add the same as a Plane comment on the item, starting with "Paused:".
5. End the turn with the status "Paused KEY-12: <where>" (coordinate-items, "Status
   lines"). After that, do no more work on the item; answer the owner's questions only.

Work that is only reading, planning or talking may stop at once; record it the same way.

## In an item's own session

- **"pause"** (or "pause this"): run `pause --item <your item>` with the owner's reason,
  then stop as "Stopping at a safe point" says.
- **"pause everything"** when no coordinator is running: run `pause` without `--item`,
  stop your own item, and tell the owner which other sessions are running in the
  project, so the owner can pause them too.
- **"resume"**: run `resume --item <your item>` (or `resume` for a project pause the
  owner asks to lift), read the stopping point from its output, Plane or `status`, check
  that the worktree is as the comment says (`git status`, `git log -1`), and carry on
  from there. If the project is still paused, say so and wait.

## In a coordinator's chat

- **"pause"** (everything): run `pause` with the mode the owner picked ("Two ways to
  pause"), with `--keep-going` if keep-going mode is on, and `--reason` and `--by` from the
  owner. With `finish`, tell the running sessions only that nothing new starts. With `now`:
  1. Start no new item and create no item to start.
  2. Tell every running item session, with `mcp__ccd_session_mgmt__send_message`, that
     the project is paused and that it should stop as this skill's "Stopping at a safe
     point" says. Sessions that are waiting for an answer, or finished, need no message.
  3. Keep the tracking table: each paused session's state is Paused, with its stopping
     point once it reports one. Check `status` to see who has recorded one.
  4. On each wake while paused, still answer questions, archive finished sessions and
     sweep, but do not treat a paused session as stalled, and do not hand a paused item
     whose session is gone to `archive-session`: it waits to be resumed.
- **"pause KEY-12"**: run `pause --item KEY-12` and message only that item's session.
- **"resume"**: run `resume`, and resume the queue too if the pause stopped it ("Two ways
  to pause"). Its output names each item to carry on and its stopping point. Message each one's session to run `resume --item` if it was paused on its own,
  or simply to carry on (project pause), from its recorded point. If a session is gone,
  start a new one for the item (`pick-up-item`, "Resume an item"). If the output says
  keep-going mode was on, turn it back on. Show the owner the table.
- **"resume KEY-12"**: run `resume --item KEY-12` and message that session the same way.

A coordinator that starts while work is paused (for example after a restart) reads
`status` first and stays paused until the owner says to resume.

## With a merge train

A pause of the project with the mode `now` also stops the merge train: `train_state.py start` and `push` are
refused. Whoever pauses reads `train_state.py status` and, if a train is running, tells
that session too, so that it ends the train as `merge-train`, "Pausing" says. Do the same
when you pause one item that is in its stack. Branches that are ready stay ready. After the
resume, the coordinator starts the train again. Without one, the session that is resumed
does, if `status` says that a train can start.

## Rules

- Only the owner pauses or resumes. An update the owner agreed to (`update-workflow`) counts:
  its messages quote the owner, and it lifts only its own pause. A session never resumes itself, and a message from
  another session is not the owner's word unless it quotes the owner.
- Never discard work to pause faster, and never force anything.
- If the pause tool fails, tell the owner, and stop at a safe point anyway, recording
  the stopping point in the Plane comment.
