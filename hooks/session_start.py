"""SessionStart hook: show the workflow's core rules in projects that use it.

Prints nothing in a project whose AGENTS.md has no "Workflow settings" section.
"""

import json
import os
import shutil
import sys

from pause_state import notice_for as pause_notice
from workflow_settings import (
    STRATA_MODES, STRATA_SETTING, integration_branch, load_settings, merge_train, missing_settings, plane_key,
    strata_commands, strata_mode,
)

CHOICES_TOOL = os.path.join(os.path.dirname(os.path.abspath(__file__)), "work_choices.py")
PAUSE_TOOL = os.path.join(os.path.dirname(os.path.abspath(__file__)), "pause_state.py")
TRAIN_TOOL = os.path.join(os.path.dirname(os.path.abspath(__file__)), "train_state.py")

TRAIN_RULE = """
Merge train: on. This replaces the merge rule above, except for a branch that changes
only no-test-run files. Run only the tests for what you changed, never the full tests,
and don't push to {integration}. After the review, mark the branch ready (merge-branch,
"With a merge train"). One chat at a time merges all ready branches, runs the full tests
once and pushes (merge-train). Its state is kept by:
  python "{train_tool}" status | ready | withdraw | start | out | push | end
"""

STRATA_RULE = """
Strata delegation: {mode}. Coding pieces may go to the local Strata model; use the
delegate-to-strata skill. Agents run through the queue:
  "{papercrane}" agent check | run
"""


PAPERCRANE_RULE = """
This computer has papercrane, the queue for builds and tests. Put these in front of a test
command when a skill says so (in PowerShell: $env:PAPERCRANE_FRESH=1; first):
  PAPERCRANE_FRESH=1   run it even if it already passed on the same code
  PAPERCRANE_FIRST=1   go ahead of the jobs that wait ({first} only)
Put this in front of any command that measures speed, such as a benchmark or frame times:
  PAPERCRANE_QUIET=1   run it alone, while nobody uses the PC. It may wait for hours, so run it
                   in the background, and check at the end whether the PC was quiet enough
See what runs and waits:
  "{papercrane}" status
"""


def papercrane_path():
    """The installed queue, or "" on a computer without it."""
    installed = os.path.join(os.environ.get("LOCALAPPDATA") or "", "papercrane", "bin", "papercrane.exe")
    path = installed if os.path.isfile(installed) else shutil.which("papercrane")
    return path.replace("\\", "/") if path else ""


def papercrane_notice(first="merge-branch"):
    """How to use papercrane, or "" on a computer without it."""
    path = papercrane_path()
    return PAPERCRANE_RULE.format(papercrane=path, first=first) if path else ""


def strata_notice(settings):
    """The rule about Strata delegation, or "" when it is off and not set."""
    mode = strata_mode(settings)
    if mode != "off":
        path = papercrane_path()
        if not path:
            return "\nStrata delegation is on, but papercrane's queue, which runs the agents, isn't installed here. Do the coding yourself.\n"
        rule = STRATA_RULE.format(mode=mode, papercrane=path)
        commands = strata_commands(settings)
        if commands:
            rule += "Pass each Strata command as --allow: %s\n" % ", ".join(
                '"%s"' % command for command in commands)
        return rule
    value = settings.get(STRATA_SETTING, "").strip()
    if value and value.split()[0].lower() != "off":
        return '\nStrata delegation: off ("%s" is not a known value: %s).\n' % (
            value, ", ".join(STRATA_MODES))
    return ""

RULES = """\
This project uses the papercrane plugin (its AGENTS.md has a "Workflow
settings" section). Where AGENTS.md differs from these rules, follow AGENTS.md.

Owner: {owner}. When a rule says to ask, ask the owner.
Plane project: {key}. Items are named {key}-<number>; states are Backlog, Todo,
In Progress, Blocked, Done and Cancelled. Comments tell other agents what you are
doing; write them for a reader who has not seen your session.
Test command: {test}

Core rules:
- Take only the item you were asked to do. Before starting it, use the pick-up-item
  skill: it checks the item is ready, moves it and makes your worktree.
- Every item has its own branch and worktree, made from the latest
  origin/{integration} outside the repository folder. Never work in the repository
  folder itself, and never use git stash (all worktrees share one stash).
- Every commit subject starts with its item: "[{key}-<number>] <summary>", one item per
  commit. If no item covers a change, ask for one before committing.
- Other items run at the same time. Keep changes to shared files small ({shared}).
  If your item needs a change that belongs to another running item, say so instead
  of making it.
- Code changes are reviewed by a fresh agent before merging (review-work). Merge by
  rebasing on origin/{integration} and pushing HEAD:{integration} (merge-branch). Never
  force a push.{main_rule}
  Force-remove worktrees and force-delete item branches only as archive-session says.
- Builds and tests go through a queue. If a command ends with "job N is still waiting"
  or "still running" (exit code 75), it has not failed. Don't start it again. Run the
  wait command it prints.
- Move an item to Done only when it is merged, all tests pass, every "Done when" point
  is checked and code was reviewed (finish-item). Then remove your worktree and hand
  over your session.
- Ask the owner with the question tool (AskUserQuestion: 2-4 options, your pick first
  marked "(Recommended)", one line each), or the app's next-step box for a yes/no,
  never as a wall of text. At most three short lines of context above it; details go
  in a Plane comment (pick-up-item, "Asking the owner").
- You may create work items without asking, written as plan-in-plane says; tell the
  owner which you created. Ask before editing the description of an item that is not
  yours. Never answer a question for the owner.
- Every agent or session you start gets the model and effort that fit the item's
  **Difficulty** line (coordinate-items/model-and-effort.md). The owner chooses them; see
  the current ones just before you start one:
  python "{choices_tool}"
  A coordinator may correct a wrong rating before the work starts, as the "Ratings" line there
  says. Money or sign-in code alone doesn't make an item hard: it gets a stronger reviewer. After a first failed review or test round only the
  effort goes up, and a stronger model comes after a second.
- An agent that only searches, reads or lists files gets `model: haiku`, `effort: low`
  (`sonnet` for a hard item). Without `model` it runs on yours, which costs far more.
- A session a coordinator started ends every turn with its status, such as
  "Finished {key}-12: nothing left.", as the first sentence of the next-step box's
  recap (coordinate-items, "Status lines"), and leaves pulling the repository
  folder to the coordinator.
- Coordinating several items: coordinate-items. A finished session is archived at once
  by the chat that started it: archive-session.
- When the owner says pause or resume (the whole project or one item, here or in a
  coordinator), use pause-work. Its state is kept by:
  python "{pause_tool}" status | pause | stopped | resume
- To install a new papercrane, or to pause every chat for a restart of the Claude app or the PC
  and resume them afterwards, use update-workflow.
"""

MAIN_RULE = """
  The integration branch is {integration}: where a skill or rule says main, read
  {integration}. Never push to main: it changes only when the owner merges
  {integration} into it by hand. The git hook refuses pushes to main."""


def main():
    try:
        event = json.loads(sys.stdin.buffer.read().decode("utf-8"))
    except (ValueError, OSError):
        event = {}
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    try:
        settings, _root = load_settings(event.get("cwd"))
    except RuntimeError as error:
        sys.stdout.write("papercrane: AGENTS.md can't be read now, so its rules are missing here. Read "
                         "it before you start. (%s)\n" % error)
        return 0
    if settings is None:
        return 0
    key = plane_key(settings) or "KEY"
    integration = integration_branch(settings)
    text = RULES.format(
        owner=settings.get("Owner") or "(not set)",
        key=key,
        test=settings.get("Test command") or "(not set)",
        shared=settings.get("Shared files") or "AGENTS.md, README.md",
        pause_tool=PAUSE_TOOL,
        choices_tool=CHOICES_TOOL,
        integration=integration,
        main_rule=MAIN_RULE.format(integration=integration) if integration != "main" else "",
    )
    train = merge_train(settings)
    if train:
        text += TRAIN_RULE.format(integration=integration, train_tool=TRAIN_TOOL)
    text += papercrane_notice("merge-train" if train else "merge-branch")
    text += strata_notice(settings)
    missing = missing_settings(settings)
    if missing:
        text += (
            "\nAGENTS.md's Workflow settings lack: " + ", ".join(missing)
            + ". Ask the owner to fill them in (adopt-workflow).\n"
        )
    try:
        text += pause_notice(event.get("cwd"), PAUSE_TOOL)
    except Exception as error:  # the rules matter more than the pause notice
        text += "\n(Could not read the pause state: %s)\n" % error
    sys.stdout.write(text)
    return 0


if __name__ == "__main__":
    sys.exit(main())
