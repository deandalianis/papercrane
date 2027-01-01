---
name: update-workflow
description: Use when a notice says that an update of dean-agent-workflow or buildq is ready, when the owner asks to update, upgrade or install a new version of either, when a scheduled task or the owner says to resume the work after an update or a restart of the Claude app, or when an update stopped halfway.
---

# Update the workflow or buildq

An update must not cost running work. The owner is asked first. Then the running chats in
all projects are paused, the update is installed, the Claude app is restarted if needed, and
the same chats carry on.

One chat does this: the one where the owner answered. The tool is `hooks/update_flow.py` in
the plugin's folder (two folders above this skill's folder). It keeps what must outlast a
restart.

```
python "<plugin>/hooks/update_flow.py" check [--force]
python "<plugin>/hooks/update_flow.py" answer asked | later | skip
python "<plugin>/hooks/update_flow.py" begin --chats - [--mode now|finish]
python "<plugin>/hooks/update_flow.py" mode now | finish
python "<plugin>/hooks/update_flow.py" wait [--minutes 15]
python "<plugin>/hooks/update_flow.py" install [buildq | plugin]
python "<plugin>/hooks/update_flow.py" before-restart | restarted | status
python "<plugin>/hooks/update_flow.py" next [--count 4]
python "<plugin>/hooks/update_flow.py" mark <chat id> resumed | gone
python "<plugin>/hooks/update_flow.py" end [--anyway]
```

If `status` shows an update that is already going on, don't begin another. Go on with it
where it stands, or ask the owner if another chat is still driving it.

## Ask the owner

1. Run `check --force`. If nothing is newer, say so and stop.
2. Run `answer asked`, so that no other chat asks the same.
3. Ask with the question tool. Say which versions are ready, and that the plugin needs a
   restart of the Claude app while buildq does not. The options:
   - **Pause now and update (Recommended):** every chat stops at a safe point.
   - **Finish first, then update:** running items are finished, and nothing new starts. This
     can take hours.
   - **Update without pausing:** builds wait a moment. With a plugin update, a restart
     cuts off whatever still runs.
   - **Later:** you are asked again tomorrow.
4. "Later": run `answer later`. If the owner never wants this version: `answer skip`.

"Update without pausing" is `begin` with an empty list (`[]`), then "Install".

## Pause

1. List the chats with `mcp__ccd_session_mgmt__list_sessions`, with a limit of 200. Take those whose
   `state` is "working". Leave out chats that are idle, finished or waiting for the owner:
   they do nothing until someone writes to them. Leave out yourself.
2. Give them to the tool on its standard input, with `--mode now` or `--mode finish`:

   ```
   python "<plugin>/hooks/update_flow.py" begin --mode now --chats - <<'END'
   [{"id": "local_...", "title": "...", "cwd": "...", "startedBy": "local_..."}]
   END
   ```

   Write folders with forward slashes. Keep `startedBy`: coordinators are told to go on at
   the end. The tool pauses each project that the owner had not paused already.
3. Send the text that `begin` prints to each chat it shows as "asked" (`SendMessage`). Add
   the owner's answer word for word, because a chat only pauses on the owner's word.
4. Run `wait` in the background. It ends when every chat has stopped, or after its time.
   - **Mode now:** 15 minutes. Then tell the owner which chats have not stopped and ask:
     wait longer, or go on anyway. A chat that ended its turn without recording it has stopped.
   - **Mode finish:** use `--minutes 240`, and look at the list again each time it ends. If
     the owner gets tired of waiting, `mode now` switches over. Send the new text to the
     chats that are still "asked".

## Install

Run `install` in the background: it waits for running builds. It installs buildq first and
the plugin last, checks each, and puts the old one back if it doesn't work.

- **Something failed:** tell the owner what, in one line. The rest of the steps are the same.
- **No restart needed:** go to "Resume".
- **Restart needed:** go to "Restart". If nothing was paused, only tell the owner that a
  restart is needed, and run `end`.

## Restart

Only the owner can restart the Claude app. Never close it yourself.

1. Run `before-restart`.
2. Make a one-time scheduled task (`mcp__scheduled-tasks__create_scheduled_task`, or
   `update_scheduled_task` if it exists), with the id `resume-after-update`, due in 4
   minutes, and this prompt with the real path and this chat's id:

   > The owner chose to pause all work for an update and to have it resumed after the
   > restart of the Claude app. Read `<newest plugin folder>/skills/update-workflow/SKILL.md`
   > and do its section "After the restart". The chat that drives the update is <chat id>.

   The newest folder is the `installPath` in `~/.claude/plugins/installed_plugins.json`. If the
   task is due while the app is closed, it runs when the app starts.
3. Ask the owner to quit the app completely, also from the system tray, and to open it
   again. Say that the work then goes on by itself, and that "resume" in this chat does the
   same if it doesn't.

## After the restart

You are the scheduled task, or the owner said "resume".

1. Run `restarted`.
   - **Yes (0):** go to "Resume".
   - **Not yet (3):** resume nothing. As the scheduled task, send the driving chat "The app
     was not restarted yet" and end. The driving chat makes the task due again in 15
     minutes, at most four times, and then waits for the owner.
   - **Can't tell (2):** as the scheduled task, look at `list_sessions`. If chats that were
     working before show no process (`live` is false), the app was restarted. Otherwise do
     as for "not yet".
2. If `status` says that no update is going on, someone was faster. End.

## Resume

1. Run `next`. It lifts the pauses this update made and prints up to four chats, each with
   its message. Send each message (`SendMessage`).
2. `mark` each chat as `resumed` when the message was delivered, or `gone` if the chat no
   longer exists. For a work item whose chat is gone, tell its coordinator or the owner.
3. Wait two minutes and go on with step 1 until nothing is left. Starting all at once would
   fill the build queue.
4. Run `end`. If it refuses, do what it says. Then tell the owner, in a few lines: what was
   installed, how many chats go on, and each one that doesn't, with the reason.

What the owner had paused, or paused in the meantime, stays paused. Never lift that.
If the owner cancels an update, skip "Install" and do "Resume".

## When you are told to stop for an update

You are one of the paused chats. Do what the message says, run its `stopped` command and end
your turn. You don't need to be told anything else: the update remembers you.
