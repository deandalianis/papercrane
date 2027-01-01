# Updating without losing running work

## Why

The plugin updates itself from GitHub at any moment, and a buildq update restarts the
queue, while many chats in several projects are working. The owner wants to be asked
first, and to have everything paused, updated, restarted if needed and resumed.

## Goals

- One question per new version: pause and update, update without pausing, or later.
- One pause and one resume across all projects, also for chats without a work item.
- Only what the update paused is resumed. What the owner had paused stays paused.
- A failed update puts the old version back and resumes the work.

Not goals: restarting the Claude app (only the owner can), updating other plugins, and
several PCs.

## Approaches

| | Trade-off |
|---|---|
| **A tool with a state file, driven by a skill in one chat (chosen)** | The tool keeps what must survive a restart. The chat does what only a chat can: ask, and message other chats. |
| Only a skill | Less code, but the list of chats is lost when the app restarts. |
| A hook that does it all | A hook can't ask the owner or message chats. |

## How it works

`hooks/update_flow.py` keeps `<Claude config>/dean-agent-workflow/update.json`. The
`update-workflow` skill drives it.

1. **Notice.** `UserPromptSubmit` runs `update_offer.py`. At most every 6 hours it fetches
   the plugin's marketplace clone and compares both versions on its `main` with the
   installed ones. With a newer one, chats see a short notice until one of them has asked.
   Chats that a coordinator started ignore it. "Later" is quiet for 24 hours.
2. **Pause.** The chat gives the tool the list of working chats. The tool pauses each
   workflow project that isn't paused yet, in the project's own pause state, and keeps the
   list. Each chat is told to stop at a safe point and to record it with `stopped`.
   Chats that started a listed chat are noted as coordinators and told only on resume.
3. **Wait** up to 15 minutes, then ask the owner whether to go on.
4. **Install.** buildq is built from the new source and installs itself after running builds
   end. The plugin is updated with the app's own `claude.exe` (`CLAUDE_CODE_EXECPATH`). Each
   part is checked. If one fails, its old copy is put back.
5. **Restart**, only when the plugin changed. A one-time scheduled task starts the resume.
   If it comes due while the app is closed, it runs at the next launch. The tool compares
   the app's process with the one from before, so the task can tell that no restart
   happened yet.
6. **Resume** a few chats at a time, each with its stopping point, then report.

## Two ways to pause

The owner can stop everything now, or let running items finish and start nothing new. Both
work for an update and for a normal pause of one project, and the owner can switch.
While a project finishes up, an item with a branch counts as running. The Git guard refuses
worktrees for other items, and merge trains go on.

## Checked on 2027-01-01

A one-time scheduled task sent a message to two idle chats, and both started a turn. Not
checked yet: the same after a real restart of the app.

## Decisions worth knowing

- **`autoUpdate` must be off** for the plugin's marketplace, or the app updates it without asking.
- **A pause is lifted only if it is still ours.** Each pause carries the update's id. If the
  owner paused again or changed it in the meantime, it stays.
- **Chats waiting for the owner** aren't told to stop. They do nothing until answered.
- **Fallback.** If the scheduled task can't run, "resume" in any chat does the same.
