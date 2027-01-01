# Updates and restarts that don't lose running work

Date: 2027-01-01. Status: agreed with Dean in chat, built on branch `update-flow`.

## Why

About twenty chats work at the same time. A new version of the plugin or of deanery, or a
restart of the Claude app, should not cost any of their work.

## What Dean asked for

- Be asked, before an update that interrupts work, whether to pause all running work. On yes:
  pause, install, ask for a restart if needed, and resume everything that was running.
- Two ways to pause: stop everything now, or let running items finish and start nothing new.
- `autoUpdate` stays on. Updates work around it.

## How each kind of update works

| What is new | Who installs it | Interrupts work? |
| --- | --- | --- |
| Skills, rules, hook scripts | The app, by itself | No. Running chats switch over with their next message or command. |
| The list of hooks (`hooks.json`) | The app, by itself | A restart is needed, which can wait. The notice says so. |
| deanery | `update-workflow`, after asking | Running builds are finished first. Waiting jobs stay in line. |
| The Claude app, Windows | Dean | `update-workflow` pauses everything before and resumes it after. |

The plugin's own updates used to need a restart because a chat keeps the hook commands it
started with. `hooks.json` now names `run_hook.py`, which hands each event to the newest
installed copy. If that copy breaks, the chat's own copy runs.

## Decisions

- **The state is written before anything is paused**, so a crash can't leave a pause that
  nobody knows about. A forgotten update is announced in the next chat after 45 minutes.
- **Projects are kept by their main folder**, because a worktree can be removed meanwhile.
- **Only the update's own pauses are lifted.** What Dean paused or resumed himself stays.
- **A chat is listed again until it is marked as resumed**, so a crash can't skip one.
- **The prompt hook never uses the network.** The app keeps the marketplace's clone up to
  date, and the hook reads deanery's version from it.
- **While a project finishes up**, an item with a branch counts as running. The Git guard
  refuses worktrees for other items, except those that repair the integration branch. Merge
  trains go on.
- **The restart is Dean's.** A one-time scheduled task resumes the work afterwards, and
  "resume" in any chat does the same.

## Checked

On 2027-01-01 a one-time scheduled task sent a message to two idle chats, and both started a
turn. Not checked: the same after a real restart of the app.
