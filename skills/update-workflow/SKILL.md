---
name: update-workflow
description: Use when a notice says that a new papercrane is ready or that paused work was forgotten, when the owner asks to update, upgrade or install papercrane or this plugin, wants to restart the Claude app or the PC without losing running work, or says to resume everything after a restart, or when a scheduled task resumes the work after one.
---

# Update, or restart, without losing running work

The Claude app installs new versions of this plugin by itself, and running chats follow
them. Two things do interrupt work: installing a new papercrane, and restarting the Claude app
or the PC. For those, all running chats in all projects are paused and resumed afterwards.

One chat does this: the one where the owner answered. The tool is `hooks/update_flow.py` in
the plugin's folder (two folders above this skill's folder). It keeps what must outlast a
restart.

```
python "<plugin>/hooks/update_flow.py" check [--fetch]
python "<plugin>/hooks/update_flow.py" answer asked | later | skip
python "<plugin>/hooks/update_flow.py" begin --chats - --said "<the owner's answer>" [--mode now|finish] [--queue] [--restart]
python "<plugin>/hooks/update_flow.py" add --chats -
python "<plugin>/hooks/update_flow.py" mode now | finish
python "<plugin>/hooks/update_flow.py" wait [--minutes 15]
python "<plugin>/hooks/update_flow.py" install
python "<plugin>/hooks/update_flow.py" before-restart | restarted | status
python "<plugin>/hooks/update_flow.py" next [--count 4]
python "<plugin>/hooks/update_flow.py" mark <chat id> resumed | gone
python "<plugin>/hooks/update_flow.py" end [--anyway]
```

Run `status` first. If an update is already going on, don't begin another. If a notice said
it was forgotten, ask the owner whether to go on with it or to resume everything ("Resume").
Otherwise another chat drives it: leave it alone.

## Ask the owner

1. Run `check --fetch`. If nothing is newer and no restart is wanted, say so and stop.
2. If the owner brought it up in this chat, skip this step. Otherwise run `answer asked`. If it
   fails, another chat is asking: stop.
3. Ask with the question tool. For a new papercrane, say that running builds are finished first
   and waiting ones stay in line. The options:
   - **Install now (Recommended):** nothing is paused. Chats only wait longer for a build.
   - **Pause everything first:** every chat stops at a safe point, and keeps its place.
   - **Drain and pause:** items in progress are finished first, and nothing new starts. This can take hours.
   - **Later:** the question comes back tomorrow.

   For a restart, ask only "Pause" or "Drain and pause", unless the owner
   already said which. If a new papercrane is ready too, ask whether to install it on the way.
4. "Later": run `answer later`. If the owner never wants this version: `answer skip`.

"Install now" is `begin --queue` with an empty list (`[]`), then "Install".

## Pause

1. List the chats with `mcp__ccd_session_mgmt__list_sessions`, with a limit of 200. Take those whose
   `state` is "working". The others do nothing until someone writes to them. Leave out yourself.
2. Give them to the tool on its standard input. Add `--queue` if the owner agreed to
   install it, and `--restart` if the app or the PC will be restarted:

   ```
   python "<plugin>/hooks/update_flow.py" begin --queue --mode now --said "<answer>" --chats - <<'END'
   [{"id": "local_...", "title": "...", "cwd": "...", "startedBy": "local_..."}]
   END
   ```

   Write folders with forward slashes. Keep `startedBy`: coordinators are told to go on too.
3. For a restart, make the scheduled task now ("Restart", step 1), due in two hours. It is the
   safety net in case this chat dies.
4. Send the text that `begin` prints to each chat it shows as "asked" (`SendMessage`).
   If it shows that a project could not be paused, run `mode` with the same mode to try again.
5. Run `wait` in the background. It ends when every chat has stopped, or after its time.
   - **Mode now:** 15 minutes. Then look at the chats that are left. One that is no longer
     "working" has stopped. For the others ask the owner: wait longer, or go on anyway.
   - **Mode finish:** use `--minutes 240`, and again each time it ends. If the owner doesn't
     want to wait any longer, run `mode now` and send the new text to the chats still "asked".

If the owner cancels, do "Resume".

## Install

Run `install` in the background: it waits for running builds. It builds papercrane, installs it,
checks it, and puts the old one back if it doesn't work. If it fails, tell the owner why in
one line. You may run it again. Don't end the update while it runs.

Then go to "Restart" if the owner wanted one, otherwise to "Resume".

## Restart

Only the owner restarts the Claude app or the PC. Never do it yourself.

1. Make a one-time scheduled task (`mcp__scheduled-tasks__create_scheduled_task`) with the id
   `resume-<id of this update>` (`status` shows it) and this prompt, with the real path and
   this chat's id:

   > The owner paused all work for a restart and wants it resumed afterwards. Read
   > `<plugin>/skills/update-workflow/SKILL.md` and do its section "After the restart". The chat
   > that drives this is <chat id>.

   If the task is due while the app is closed, it runs when the app starts.
2. List the chats again. Give every one that is "working" to `add`, also if it had stopped
   before, and have it stop too.
3. Run `before-restart`, and make the task due in 4 minutes (`update_scheduled_task`).
4. Ask the owner to quit the app completely, also from the system tray, and to open it
   again. Say that the work then goes on by itself, and that "resume" in this chat does the
   same if it doesn't.

## After the restart

You are the scheduled task, or the owner said "resume".

1. Run `status`. If no update is going on, someone was faster: end.
2. Run `restarted`. If the owner said "resume", go on whatever it says.
   - **Yes (0):** go to "Resume".
   - **Not yet (3):** resume nothing. Send the driving chat "The app was not restarted yet" and
     end. The driving chat makes the task due again in 15 minutes. After four times it asks
     the owner whether to resume without a restart.
   - **Too early (4):** the owner was not asked to restart yet. If the driving chat has a process
     (`live` is true), send it "Make the safety task due in two hours again" and end. It does
     that and asks the owner nothing. If it has none, go to "Resume".
   - **Can't tell (2):** look at `list_sessions`. If the driving chat has no process (`live` is
     false), the app was restarted. Otherwise do as for "not yet".

## Resume

1. Run `next`. It lifts the pauses this update made and prints up to four chats, each with
   its message. Send each message (`SendMessage`).
2. Wait two minutes, then look at each chat (`list_sessions`). If it is working, or has
   answered, run `mark <id> resumed`. If it no longer exists, run `mark <id> gone`, and tell its
   coordinator or the owner. If it does nothing, the message may be waiting for the owner's
   approval there: say so, and mark it `resumed`.
3. Go on with step 1 until nothing is left. Starting all at once would fill the build queue.
4. Run `end`. If it refuses, do what it says. Then tell the owner in a few lines: what was
   installed, how many chats go on, and each one that doesn't, with the reason.
5. Delete the scheduled task, if this chat made it.

What the owner had paused, or paused in the meantime, stays paused. Never lift that.

## When you are told to stop

You are one of the paused chats. Do what the message says, run its `stopped` command and end
your turn. The update remembers you and wakes you.
