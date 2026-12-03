---
name: coordinate-items
description: Use when asked to run, coordinate or orchestrate several Plane work items at once, or to keep ready items moving in parallel sessions, in a project whose AGENTS.md has a "Workflow settings" section.
---

# Coordinate several work items

Do this only when the owner asks. You coordinate; each item's own session does the
item's work.

## The coordinator

1. Pick the items. If the owner did not name them, choose items in Backlog or Todo
   whose "Blocked by" items are all Done and that are unlikely to change the same
   files. Say which you chose and why before you start them. If items the owner named
   are blocked or likely to change the same files, say so and ask.
2. There is no fixed limit on how many run at once. Judge by blockers and by likely
   file overlap, not by a count, and name any files two running items may share.
3. Start a separate agent session for each item
   (`mcp__ccd_session__start_session`). Do not run an item as a background agent of
   your own, because the owner cannot talk with it directly. If you cannot start
   sessions, give the owner a prompt for each item to start one with.

   Give each session the model and effort that fit its item's difficulty, as
   [model-and-effort.md](model-and-effort.md) says. Tell the owner the rating, model
   and effort you chose for each item. If you hand the owner a prompt instead, name
   the model and effort to start it with.
4. In each session's prompt:
   - name the item and say to follow the project's AGENTS.md and to use the
     `pick-up-item` skill;
   - name the other items that are running and the files they are likely to share;
   - pass on what the session needs to know about this computer, such as where a
     program it needs is installed.
5. Write no code and do none of an item's work, including its moves and comments in
   Plane. Its session does that.
6. Keep track of which sessions are working, waiting for an answer or finished. Tell
   the owner when that changes. When a session reports that its item is harder than
   rated, raise its model or effort as model-and-effort.md says ("Change course").
7. When a session is finished, check it, archive it and remove what it left with the
   `archive-session` skill. That is not item work, so step 5 does not stop you.
8. You may start a further item without asking the owner first, for example one that
   a finished item unblocks. It must be in Backlog or Todo, with every "Blocked by"
   item Done, and be unlikely to change the same files as a running item. Then tell
   the owner which item you started and why. Steps 2 to 5 still apply. If the app
   refuses to start a session on a turn the owner did not begin, propose it as a card
   instead and say so. This gives you no right to decide anything for the owner, to
   answer for the owner or to create work items.
9. After each merge to `main` that you notice, bring the repository folder up to date
   with `git pull --ff-only`, after checking that the incoming files do not clash with
   its local changes. Ask the owner before discarding any local change.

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
