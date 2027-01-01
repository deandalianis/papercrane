"""The workflow's pause state: which work is paused, since when, and where it stopped.

The state lives in one file in the repository's shared Git folder (the "common dir"),
<common dir>/dean-agent-workflow/pause.json, so the repository folder and every item
worktree read and write the same file, and nothing in it is ever committed:

    {
      "all": {"since": ..., "by": ..., "reason": ..., "keep_going": true,
              "mode": "now" or "finish", "update": <update id, if an update paused it>} or null,
      "items": {
        "DRY-12": {"since": ..., "by": ..., "reason": ..., "with_all": false,
                   "stopped": {"at": ..., "where": ..., "session": ...} or null}
      }
    }

"all" is a pause of the whole project; an item entry pauses one item, or, with
"with_all", records an item that stopped because the whole project was paused (resuming
the project removes those entries and keeps the items paused on their own).

With the mode "now" everyone stops at a safe point. With "finish" the items that run are
finished and merged as usual, and nothing new starts.

Used as a command by agents (run it from the repository folder or a worktree):

    python pause_state.py status [--item KEY-12] [--json]
    python pause_state.py pause [--item KEY-12] [--reason TEXT] [--by NAME] [--keep-going]
                          [--mode now|finish]
    python pause_state.py stopped KEY-12 --where TEXT [--session ID]
    python pause_state.py resume [--item KEY-12]

and as a module by the hooks (notice_for, item_pause_reason).
"""

import argparse
import contextlib
import datetime
import json
import os
import re
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from workflow_settings import (  # noqa: E402
    find_repository_root, load_settings, patiently, plane_key, read_text,
)

FOLDER = "dean-agent-workflow"
FILE = "pause.json"


def now():
    return datetime.datetime.now().astimezone().isoformat(timespec="minutes")


_read = read_text


def _save(path, state):
    """Replace a state file in one step."""
    temp = path + ".tmp"

    def write():
        with open(temp, "w", encoding="utf-8") as handle:
            json.dump(state, handle, indent=2, sort_keys=True)
            handle.write("\n")
    patiently(write)
    patiently(lambda: os.replace(temp, path))


def git_dirs(start):
    """Return (this checkout's git folder, the shared common folder), or (None, None)."""
    root = find_repository_root(start)
    if root is None:
        return None, None
    dotgit = os.path.join(root, ".git")
    if os.path.isdir(dotgit):
        return dotgit, dotgit
    text = _read(dotgit) or ""
    match = re.match(r"\s*gitdir:\s*(.+?)\s*$", text, re.M)
    if not match:
        return None, None
    git_dir = os.path.normpath(os.path.join(root, match.group(1)))
    common = (_read(os.path.join(git_dir, "commondir")) or "").strip()
    common_dir = os.path.normpath(os.path.join(git_dir, common)) if common else git_dir
    return git_dir, common_dir


def store_path(start):
    _git_dir, common = git_dirs(start)
    return None if common is None else os.path.join(common, FOLDER, FILE)


def current_branch(start):
    git_dir, _common = git_dirs(start)
    head = (_read(os.path.join(git_dir, "HEAD")) or "") if git_dir else ""
    match = re.match(r"ref:\s*refs/heads/(\S+)", head)
    return match.group(1) if match else None


def item_of(name, key):
    """Return "KEY-12" for a branch or item name such as "key-12-wash" or "KEY-12"."""
    if not name or not key:
        return None
    match = re.match(re.escape(key) + r"-(\d+)\b", name, re.I)
    return "%s-%s" % (key.upper(), match.group(1)) if match else None


def empty():
    return {"all": None, "items": {}}


def load(start):
    path = store_path(start)
    text = _read(path) if path else None
    if not text:
        return empty()
    try:
        state = json.loads(text)
    except ValueError:
        return empty()
    if not isinstance(state, dict):
        return empty()
    state.setdefault("all", None)
    if not isinstance(state.get("items"), dict):
        state["items"] = {}
    return state


@contextlib.contextmanager
def _locked(path, wait=10.0):
    """Hold <path>.lock while reading and writing, so two sessions do not race."""
    lock = path + ".lock"
    deadline = time.time() + wait
    while True:
        try:
            handle = os.open(lock, os.O_CREAT | os.O_EXCL | os.O_WRONLY)
            os.close(handle)
            break
        except (FileExistsError, PermissionError):  # Windows says the second while it is removed
            try:
                stale = time.time() - os.path.getmtime(lock) > 60
            except OSError:
                stale = False
            if stale:
                with contextlib.suppress(OSError):
                    os.remove(lock)
                continue
            if time.time() > deadline:
                raise RuntimeError("the state file is locked, try again in a minute (%s)" % lock)
            time.sleep(0.1)
    try:
        yield
    finally:
        with contextlib.suppress(OSError):
            os.remove(lock)


@contextlib.contextmanager
def editing(start):
    """Yield the state for changing; it is written back when the block ends."""
    path = store_path(start)
    if path is None:
        raise RuntimeError("not in a Git repository")
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with _locked(path):
        state = load(start)
        yield state
        _save(path, state)


def finishing(state):
    """Whether the project lets running items finish and starts nothing new."""
    return bool(state.get("all")) and state["all"].get("mode") == "finish"


def paused_entry(state, item):
    """Return (scope, entry) when item is paused ("item" or "all"), else (None, None).

    A project that is finishing up doesn't count: its running items go on.
    """
    entry = state["items"].get(item) if item else None
    if entry and not entry.get("with_all"):
        return "item", entry
    if state.get("all") and not finishing(state):
        return "all", state["all"]
    return None, None


def anything_paused(state):
    return bool(state.get("all")) or any(
        not e.get("with_all") for e in state["items"].values()
    )


# --- Changes ---------------------------------------------------------------------

def pause(start, item=None, reason="", by="", keep_going=False, mode="now"):
    with editing(start) as state:
        if item:
            entry = state["items"].get(item) or {}
            entry.update(since=now(), by=by, reason=reason, with_all=False)
            entry.setdefault("stopped", None)
            state["items"][item] = entry
        else:
            before = state.get("all") or {}
            state["all"] = {"since": now(), "by": by, "reason": reason, "mode": mode,
                            "keep_going": bool(keep_going or before.get("keep_going"))}
        return state


def pause_for_update(start, update, reason, mode="now", again=False):
    """Pause the project for an update, unless someone else has paused it.

    Return whether the pause is the update's. With again, only change the mode of a pause
    that is still there.
    """
    with editing(start) as state:
        before = state.get("all")
        if before and before.get("update") != update or again and not before:
            return False
        state["all"] = dict(before or {"since": now(), "by": "", "keep_going": False},
                            reason=reason, mode=mode, update=update)
        return True


def resume_after_update(start, update):
    """Lift the update's own pause; return whether it was still there."""
    with editing(start) as state:
        if (state.get("all") or {}).get("update") != update:
            return False
        state["all"] = None
        for key in [k for k, e in state["items"].items() if e.get("with_all")]:
            del state["items"][key]
        return True


def stopped(start, item, where, session=""):
    with editing(start) as state:
        entry = state["items"].get(item)
        if entry is None:
            if not state.get("all"):
                raise RuntimeError("%s is not paused and the project is not paused" % item)
            entry = {"since": state["all"]["since"], "by": state["all"].get("by", ""),
                     "reason": state["all"].get("reason", ""), "with_all": True}
            state["items"][item] = entry
        entry["stopped"] = {"at": now(), "where": where, "session": session}
        return state


def resume(start, item=None):
    """Lift a pause; return (what was lifted, the items now to be told to go on)."""
    with editing(start) as state:
        if item:
            entry = state["items"].pop(item, None)
            if entry is None:
                raise RuntimeError("%s is not paused on its own" % item)
            if state.get("all") and not finishing(state):
                # Still covered by the project pause: keep its stopping point.
                entry["with_all"] = True
                state["items"][item] = entry
                return {"item": item, "still_paused_by_all": True}, []
            return {"item": item}, [(item, entry)]
        lifted = state.get("all")
        if not lifted:
            raise RuntimeError("the project is not paused")
        state["all"] = None
        go_on = [(k, e) for k, e in state["items"].items() if e.get("with_all")]
        for key, _entry in go_on:
            del state["items"][key]
        return {"all": lifted}, go_on


# --- Notices for the hooks ---------------------------------------------------------

def describe(state):
    lines = []
    if state.get("all"):
        a = state["all"]
        lines.append("- The whole project is %s since %s%s%s." % (
            "finishing up (running items go on, nothing new starts)" if finishing(state) else "paused",
            a.get("since", "?"), " by " + a["by"] if a.get("by") else "",
            ": " + a["reason"] if a.get("reason") else ""))
        if a.get("keep_going"):
            lines.append("  Keep-going mode was on and comes back on resume.")
    for key in sorted(state["items"]):
        e = state["items"][key]
        head = "- %s is paused%s since %s%s" % (
            key, " with the project" if e.get("with_all") else "", e.get("since", "?"),
            ": " + e["reason"] if e.get("reason") and not e.get("with_all") else "")
        stop = e.get("stopped")
        if stop:
            head += "; stopped %s at: %s%s" % (
                stop.get("at", "?"), stop.get("where", ""),
                " (session %s)" % stop["session"] if stop.get("session") else "")
        else:
            head += "; not yet stopped"
        lines.append(head + ".")
    return "\n".join(lines)


def notice_for(cwd, tool_path=None):
    """Return the context to show a session in a paused project, or ""."""
    settings, _root = load_settings(cwd)
    if settings is None:
        return ""
    state = load(cwd)
    if not anything_paused(state):
        return ""
    key = plane_key(settings)
    item = item_of(current_branch(cwd), key)
    tool = 'python "%s"' % (tool_path or os.path.abspath(__file__))
    text = ["dean-agent-workflow: work is %s (pause-work skill)." % (
        "being finished before a pause" if finishing(state) else "paused"), describe(state)]
    scope, _entry = paused_entry(state, item)
    if item and scope:
        recorded = (state["items"].get(item) or {}).get("stopped")
        if recorded:
            text.append(
                "This session's item %s is paused and its stopping point is recorded. "
                "Do no more work on it until it is resumed; answer the owner's "
                "questions only." % item)
        else:
            text.append(
                "This session's item %s is paused. Finish the step you are in to a safe "
                "point (never stop mid-rebase, mid-merge or with a half-written file), "
                "commit it on your branch, record where you stopped with\n  %s stopped "
                "%s --where \"<what is done, what comes next>\"\nadd the same as a Plane "
                "comment, and end the turn with the status \"Paused %s: <where>\"."
                % (item, tool, item, item))
    elif finishing(state):
        text.append(
            "An item that is already in progress goes on as usual until it is merged and "
            "finished, with the merge train if the project has one. Start no other item, also "
            "in keep-going mode and when a finished item unblocks one (git worktree add is "
            "refused for it). Status, pause and resume: %s status | pause | resume." % tool)
    else:
        text.append(
            "Start no new item while this lasts (git worktree add is refused for paused "
            "work). Status, pause and resume: %s status | pause | resume." % tool)
    return "\n".join(text) + "\n"


def item_pause_reason(cwd, branch):
    """Reason to refuse `git worktree add` for branch, or None (used by the guard)."""
    settings, _root = load_settings(cwd)
    if settings is None:
        return None
    state = load(cwd)
    if not anything_paused(state):
        return None
    # `git worktree add ../key-13` makes a branch named after the folder.
    name = re.split(r"[/\\]", branch)[-1] if branch else branch
    item = item_of(name, plane_key(settings))
    scope, _entry = paused_entry(state, item)
    if scope is None and item and finishing(state) and not has_branch(cwd, item) and item not in repairs(cwd):
        return ("The project is finishing up (pause-work skill): %s has not been started, so it "
                "waits until the owner resumes the project." % item)
    if scope == "all":
        return ("The project is paused (pause-work skill): start no item, and make no "
                "worktree, until the owner resumes it.")
    if scope == "item":
        return ("%s is paused (pause-work skill): make no worktree for it until the "
                "owner resumes it." % item)
    return None


def repairs(start):
    """The items that repair the integration branch. Merge trains wait for them, so they may start."""
    path = store_path(start)
    with contextlib.suppress(ValueError, AttributeError, TypeError):
        train = json.loads(_read(os.path.join(os.path.dirname(path), "train.json")) or "{}")
        return list((train.get("blocked") or {}).get("by") or [])
    return []


def has_branch(start, item):
    """Whether item has a branch here, so that work on it has begun."""
    _git_dir, common = git_dirs(start)
    names = []
    for folder, _dirs, files in os.walk(os.path.join(common, "refs", "heads")):
        names += files
    for line in (_read(os.path.join(common, "packed-refs")) or "").splitlines():
        if " refs/heads/" in line:
            names.append(line.split(" refs/heads/", 1)[1].rsplit("/", 1)[-1])
    key = item.rsplit("-", 1)[0]
    return any(item_of(name, key) == item for name in names)


# --- Command line ------------------------------------------------------------------

def _key(cwd):
    settings, _root = load_settings(cwd)
    return plane_key(settings) if settings else ""


def _normal_item(cwd, text):
    if not text:
        return None
    return item_of(text, _key(cwd)) or text.upper()


def main(argv=None):
    parser = argparse.ArgumentParser(prog="pause_state.py", description=__doc__.split("\n")[0])
    parser.add_argument("--cwd", default=os.getcwd(), help="a folder in the repository")
    sub = parser.add_subparsers(dest="command", required=True)
    p = sub.add_parser("status")
    p.add_argument("--item")
    p.add_argument("--json", action="store_true")
    p = sub.add_parser("pause")
    p.add_argument("--item")
    p.add_argument("--reason", default="")
    p.add_argument("--by", default="")
    p.add_argument("--keep-going", action="store_true",
                   help="keep-going mode was on; it comes back on resume")
    p.add_argument("--mode", choices=("now", "finish"), default="now",
                   help="now: stop at a safe point; finish: let running items finish, start nothing new")
    p = sub.add_parser("stopped")
    p.add_argument("item")
    p.add_argument("--where", required=True)
    p.add_argument("--session", default="")
    p = sub.add_parser("resume")
    p.add_argument("--item")
    args = parser.parse_args(argv)
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    cwd = args.cwd
    try:
        if store_path(cwd) is None:
            sys.stderr.write("Not in a Git repository: %s\n" % cwd)
            return 2
        item = _normal_item(cwd, getattr(args, "item", None))
        if args.command == "status":
            state = load(cwd)
            if args.json:
                print(json.dumps(state, indent=2, sort_keys=True))
            elif item:
                scope, entry = paused_entry(state, item)
                print("%s is %s." % (item, "paused (%s)" % scope if scope else "not paused"))
                if not scope and finishing(state):
                    print("The project is finishing up: go on only if %s is already in progress." % item)
                stop = (state["items"].get(item) or {}).get("stopped")
                if stop:
                    print("Stopped %s at: %s" % (stop.get("at"), stop.get("where")))
            else:
                print(describe(state) if anything_paused(state) or state["items"]
                      else "Nothing is paused.")
            return 0
        if args.command == "pause":
            if item and args.mode == "finish":
                raise RuntimeError("Only the whole project can finish up. Pause one item with --mode now.")
            state = pause(cwd, item, args.reason, args.by, args.keep_going, args.mode)
            print("%s.\n%s" % ("The whole project is finishing up" if args.mode == "finish"
                               else "Paused %s" % (item or "the whole project"), describe(state)))
            return 0
        if args.command == "stopped":
            state = stopped(cwd, item, args.where, args.session)
            print("Recorded where %s stopped.\n%s" % (item, describe(state)))
            return 0
        lifted, go_on = resume(cwd, item)
        if lifted.get("still_paused_by_all"):
            print("%s is no longer paused on its own, but the whole project still is." % item)
            return 0
        print("Resumed %s." % (item or "the whole project"))
        if lifted.get("all", {}).get("keep_going"):
            print("Keep-going mode was on before the pause: turn it back on.")
        for key, entry in go_on:
            stop = entry.get("stopped") or {}
            print("- Tell %s to go on%s from: %s" % (
                key, " (session %s)" % stop["session"] if stop.get("session") else "",
                stop.get("where") or "(it recorded no stopping point)"))
        still = load(cwd)
        if anything_paused(still):
            print("Still paused:\n" + describe(still))
        return 0
    except RuntimeError as error:
        sys.stderr.write("%s\n" % error)
        return 1


if __name__ == "__main__":
    sys.exit(main())
