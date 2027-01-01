---
name: coordinate-items
description: Use when asked to run, coordinate or orchestrate several Plane work items at once, to keep ready items moving in parallel sessions, or to clean up finished item sessions, in a project whose AGENTS.md has a "Workflow settings" section.
---

# Coordinate several work items

`<integration>` below is the integration branch: the "Integration branch" Workflow
setting, or `main` when it is unset.

Do this only when the owner asks. You coordinate; each item's own session does the
item's work.

## Keep-going mode

By default you start the items the owner names, or that you chose and told the owner
about, and then only items that a finished item unblocks.

When the owner says, at the start or at any time later in your chat, to keep going
(for example "keep it running", "keep starting items", "work through the backlog"),
you are in keep-going mode until the owner says to stop. Then, on every wake, start
every item that is ready (step 1's checks) as long as it is unlikely to change the
same files as a running item and the build queue has room (step 2), without asking first. You may also create work items
for work that the running items show is needed (`plan-in-plane`), and start them when
they are ready. Tell the owner, in one line each, what you started or created and why.
Stop starting new items when nothing is ready, when the owner says stop, when the
owner pauses the project, or when the app refuses to start sessions (then propose them
as cards and say so).

## Pause and resume

When the owner says to pause or resume, everything or one item, use the `pause-work`
skill. It keeps the pause in a state file that every session in the project sees, so
a pause outlasts your chat. When you start, and on every wake, read its `status` first:
while the project is paused or finishing up, start nothing. One exception: while it finishes
up, start an item that repairs the integration branch, because merge trains wait for it.

## Starting items

1. Pick the items. If the owner did not name them, choose items in Backlog or Todo
   whose "Blocked by" items are all Done (a Cancelled blocker counts as not done: ask
   the owner) and that are unlikely to change the same files. Say which you chose and
   why. If items the owner named are blocked or likely to change the same files, say
   so and ask.
2. Run `hooks/work_choices.py` (see model-and-effort.md). If it names a limit, never let more
   items run at once in this project, other coordinators' items included. Paused items and
   ones that wait for the owner don't count. Within it, judge by blockers and by likely file
   overlap, and name any files two running items may share. If
   the session rules say this computer has papercrane, also look at its status before you
   start an item: while five or more jobs wait, start only items that need few builds
   or tests, such as research, writing or design, and leave the rest for a later wake.
3. Start a separate session for each item (`mcp__ccd_session__start_session`) with
   `context: "fresh"`, `use_worktree: false` (the session makes its own worktree from
   `origin/<integration>` with `pick-up-item`, so its branch follows the naming rule and the
   session can remove it at the end) and `wake_when_done: true` (so that you are
   woken each time it ends a turn). Do not run an item as a background agent of your
   own, because the owner cannot talk with it directly. If you cannot start sessions,
   give the owner a prompt for each item to start one with.
4. Give each session the model and effort that fit its item's difficulty, as
   [model-and-effort.md](model-and-effort.md) says. Tell the owner the rating, model
   and effort you chose for each item. If you hand the owner a prompt instead, name
   the model and effort to start it with.
5. In each session's prompt:
   - name the item and say to follow the project's AGENTS.md and to use the
     `pick-up-item` skill;
   - say that a coordinator started it, so it ends every turn with its status
     ("Status lines" below) and leaves pulling the repository folder to you;
   - name the other items that are running and the files they are likely to share;
   - pass on what the session needs to know about this computer, such as where a
     program it needs is installed.
6. Write no code and do none of an item's work, including its moves and comments in
   Plane. Its session does that.

## Status lines

A session a coordinator started ends every turn with its status, so that you can tell
its state without guessing. The status is one sentence that starts with one of these
words and the item's real identifier (never the placeholder `KEY`):

| Status | Example |
| --- | --- |
| Working | Working on SHOP-90: the price rules are written, tests next. |
| Question | Question on SHOP-90: what happens to a coupon that ran out. |
| Blocked | Blocked on SHOP-90: needs SHOP-92's tax rates. |
| Rating raised | Rating raised on SHOP-90: first failed round, needs more effort. |
| Paused | Paused SHOP-90: price rules committed, tests next. |
| Ready | Ready on SHOP-90: waiting for the train. |
| Finished | Finished SHOP-90: nothing left. |

"Ready" is only used with a merge train. A train session's status is not about one item:
"Train finished: SHOP-90 and -92 merged, -91 left out (test_coupons fails)."

Where the status goes:

- **In the Claude desktop app** (it has the next-step box, `mcp__ccd_turn__wrap_up`):
  the status is the first sentence of the box's recap. The owner sees it in the box,
  and it is the first thing in the note that wakes you. Do not also write it as a raw
  line in the message. A question goes in the box's question and buttons, or in
  `AskUserQuestion`.
- **Anywhere else:** the last line of the message is `Status: <the sentence>`.

Never put item details into the status beyond a few words; they go in the Plane
comment.

## On every wake

Each time you are woken, and when you start, do these in order:

1. **Track.** Keep a table in your chat of every running item: session, state (from
   its last status), model and effort, and what it waits for. Show the table to
   the owner when it changes. Your own messages follow the same rule as the
   sessions' ("Asking the owner" in `pick-up-item`): short, and any question asked
   with the question tool or the next-step box.
2. **Answer the statuses.**
   - QUESTION (or a session the app shows as waiting for an answer): tell the owner
     in one line which session asks what, with a link to it, so the owner can answer
     there with a click. Never answer it for the owner.
   - BLOCKED: tell the owner what is needed. If the cause is a change already on
     `<integration>` from an item that is Done, propose a fix item, or create and start it in
     keep-going mode.
   - RATING RAISED: after the first failed round raise only the effort, after the second
     the model (model-and-effort.md, "Change course").
   - PAUSED: note its stopping point in the table. It is not stalled; it waits for
     the owner to resume (`pause-work`).
   - READY: its branch waits for the train ("The merge train"). It is not stalled.
   - FINISHED: clean it up (step 4).
3. **Check Plane yourself.** For every session you track, read its item's state in
   Plane, whatever the session said. A session whose item is Done or Cancelled is
   finished even if it did not say so. A session that has shown no change over three
   wakes in a row, or is waiting with its item Blocked, is stalled: tell the owner.
4. **Clean up.** Archive each finished session and remove what it left with the
   `archive-session` skill, as soon as it is finished. A finished session is never
   kept "in case": the item's comments hold everything needed to pick it up again.
5. **Sweep.** Compare `git worktree list`, the local and remote branches named
   `<key>-*`, the items In Progress or Blocked in Plane and
   `mcp__ccd_session_mgmt__list_sessions` (with `linked: true`, and without it to find
   item sessions a past coordinator started). Anything with no live owner — a
   worktree or branch whose item is Done or Cancelled, a session whose item is Done
   or Cancelled, an item In Progress whose session is gone — goes to
   `archive-session`, or, when it is not clearly finished, to the owner as a short
   list. The merge train's worktree (`<repo-folder>-train`) stays.
6. **Pull.** After each merge to `<integration>` that you notice, bring the repository folder
   up to date with `git pull --ff-only`, after checking that the incoming files do not
   clash with its local changes. You are the only one who pulls while you run. Ask
   the owner before discarding any local change.
7. **Start more.** Unless the project is paused (`pause-work`), start each item that a finished item unblocked, or, in keep-going
   mode, every ready item (see "Keep-going mode"), as far as the build queue has room
   ("Starting items", step 2). Tell the owner which and why. If
   the app refuses to start a session on a turn the owner did not begin, propose it as
   a card instead and say so.

Starting items or creating them gives you no right to decide anything else for the
owner or to answer for the owner.

## The merge train

Only when the Workflow settings say `Merge train: on`. On every wake, after "Clean up":

1. Read `train_state.py status` (the rules at session start show its full path).
2. If it says "A train can start", start a train session as "Starting
   items" step 3 says, with the prompt "Follow AGENTS.md and drive the merge train with
   the `merge-train` skill. A coordinator started you.", and the model and effort of the
   "Merge train" row in model-and-effort.md. Never start a second one.
3. If a train is running but its session is gone, start a new train session and tell it
   that it may use `start --take-over <train>`.
4. For an item that was merged, check that its session went on with `finish-item`. If it
   did not, message it. If it is gone, start a session to finish the item from its
   "Ready to merge:" comment.
5. While no train is running, check for each item that was left out, or that must run
   `ready` again, that its session knows and works on it.
6. If `status` says that nothing goes in until a fix item is merged, start that item next.
   If it was cancelled, or the branch was repaired in another way, tell the next train
   session to use `start --anyway`. If the remote refused a push, tell the owner and
   start no train until the owner has changed something.

Archive the train session when it says "Train finished". Pull as after any merge.

## Questions

A session asks its questions in its own conversation, and the owner answers there. If
the owner wants to answer in the coordinator's chat instead, pass each question and
answer on word for word. Never answer for the owner, and do not treat a session's
report as the owner's approval.

## Sessions working side by side

Each session follows the rest of the workflow. Keep changes to files that other items
are likely to change small: AGENTS.md, README.md and the files the "Shared files"
setting names. If an item needs a change that belongs to another running item, its
session says so instead of making it.
