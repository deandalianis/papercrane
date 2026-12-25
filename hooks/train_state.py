"""The merge train's state: which branches are ready, and which chat drives the train.

Used only in projects whose Workflow settings say "Merge train: on" (merge-train skill).
The state lives next to the pause state, in the repository's shared Git folder, so every
worktree sees the same list and nothing in it is ever committed:

    {
      "ready":  [{"item", "branch", "commit", "since", "session"}, ...],   oldest first
      "train":  {"session", "since", "stack": [{"item", "branch", "commit"}, ...]} or null,
      "out":    {"DRY-13": {"why", "at", "session"}},                      left out of a train
      "merged": [{"item", "branch", "commit", "at", "session"}, ...]       the last few
    }

The file only says who waits. What is merged is read from Git every time: a branch is
merged when its commit is in origin/<integration branch>. So a crash loses nothing.

    python train_state.py status [KEY-12] [--json]
    python train_state.py ready [KEY-12] [--session ID]     from the item's worktree
    python train_state.py withdraw [KEY-12]
    python train_state.py start [--session ID] [--take-over]
    python train_state.py out KEY-13 --why TEXT
    python train_state.py end

Exit codes: 0 done, 1 refused (the reason is on stderr), 2 not a Git repository.
"""

import argparse
import contextlib
import json
import os
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import pause_state  # noqa: E402
from pause_state import FOLDER, _locked, _read, current_branch, git_dirs, item_of, now  # noqa: E402
from workflow_settings import integration_branch, load_settings, merge_train, no_test_run, plane_key  # noqa: E402

FILE = "train.json"
KEEP_MERGED = 30


class Refused(Exception):
    """The request can't be done now; the text says why and what to do."""


def git(cwd, *args):
    """Return (exit code, output) of a Git command that only reads."""
    done = subprocess.run(["git", "-C", cwd, "-c", "core.quotepath=off"] + list(args),
                          stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    return done.returncode, done.stdout.decode("utf-8", "replace").strip("\n")


def empty():
    return {"ready": [], "train": None, "out": {}, "merged": []}


def store_path(cwd):
    _git_dir, common = git_dirs(cwd)
    return None if common is None else os.path.join(common, FOLDER, FILE)


def load(cwd):
    state = empty()
    try:
        saved = json.loads(_read(store_path(cwd)) or "{}")
    except ValueError:
        saved = {}
    for name, default in empty().items():
        if isinstance(saved, dict) and isinstance(saved.get(name), type(default) if default is not None else dict):
            state[name] = saved[name]
    return state


@contextlib.contextmanager
def editing(cwd):
    """Yield the state for changing; it is written back unless the block fails."""
    path = store_path(cwd)
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with _locked(path):
        state = load(cwd)
        yield state
        with open(path + ".tmp", "w", encoding="utf-8") as handle:
            json.dump(state, handle, indent=2, sort_keys=True)
            handle.write("\n")
        os.replace(path + ".tmp", path)


class Project:
    def __init__(self, cwd):
        settings, _root = load_settings(cwd)
        self.cwd = cwd
        self.settings = settings or {}
        self.on = merge_train(self.settings)
        self.key = plane_key(self.settings)
        self.target = "origin/" + integration_branch(self.settings)

    def merged(self, commit):
        return git(self.cwd, "merge-base", "--is-ancestor", commit, self.target)[0] == 0

    def tip(self, branch):
        code, commit = git(self.cwd, "rev-parse", "--verify", "--quiet", "refs/heads/%s^{commit}" % branch)
        return commit if code == 0 else None


def who(entry):
    return "%s (session %s)" % (entry["item"], entry["session"]) if entry.get("session") else entry["item"]


def settle(project, state):
    """Move ready branches that are in the integration branch to merged; return them."""
    done = [e for e in state["ready"] if project.merged(e["commit"])]
    state["ready"] = [e for e in state["ready"] if e not in done]
    for entry in done:
        state["merged"].append(dict(entry, at=now()))
    state["merged"] = state["merged"][-KEEP_MERGED:]
    return done


def ready(project, state, item, session):
    branch = current_branch(project.cwd)
    mine = item_of(branch, project.key)
    if not mine:
        raise Refused("This folder is not on an item branch (%s). Run it in the item's worktree, "
                      "and finish a rebase first." % (branch or "no branch"))
    if item and item != mine:
        raise Refused("This worktree is for %s, not %s." % (mine, item))
    if git(project.cwd, "status", "--porcelain")[1]:
        raise Refused("Some changes are not committed. Commit or remove them first.")
    commit = project.tip(branch)
    if git(project.cwd, "merge-base", "--is-ancestor", project.target, commit)[0] != 0:
        raise Refused("%s has moved on. Rebase on it first (merge-branch, step 2), then try again." % project.target)
    code, files = git(project.cwd, "diff", "--name-only", "--no-renames", "-z", project.target, commit)
    files = [f for f in files.split("\0") if f]
    if code == 0 and not files:
        raise Refused("%s has nothing to merge." % branch)
    if no_test_run(project.settings, files):
        raise Refused("%s changes only files that need no test run, so it needs no train. Push it "
                      "yourself (merge-branch, step 4)." % branch)
    state["ready"] = [e for e in state["ready"] if e["item"] != mine]
    state["ready"].append({"item": mine, "branch": branch, "commit": commit, "since": now(), "session": session})
    state["out"].pop(mine, None)
    print("%s is ready at %s." % (mine, commit[:10]))
    if state["train"]:
        print("A train is running%s. It looks for more ready branches before it stops, so end your turn."
              % by(state["train"]))
    else:
        print("No train is running.")


def by(train):
    return " since %s%s" % (train.get("since", "?"), " in session " + train["session"] if train.get("session") else "")


def start(project, state, session, take_over):
    pauses = pause_state.load(project.cwd)
    if pauses.get("all"):
        raise Refused("The project is paused (pause-work). Start no train until the owner resumes it.")
    if state["train"] and not take_over:
        raise Refused("A train is running%s. Leave it alone: it looks for more ready branches before it "
                      "stops. Only if that chat is gone, use: start --take-over" % by(state["train"]))
    report_merged(settle(project, state))
    stack, keep = [], []
    for entry in state["ready"]:
        tip = project.tip(entry["branch"])
        if tip is None:
            print("%s: its branch %s is gone, so it is no longer ready." % (entry["item"], entry["branch"]))
            continue
        keep.append(entry)
        if tip != entry["commit"]:
            print("%s has new commits since it was ready, so it is left out. Its session must run ready "
                  "again." % who(entry))
        elif pause_state.paused_entry(pauses, entry["item"])[0]:
            print("%s is paused, so it is left out." % entry["item"])
        else:
            stack.append({name: entry[name] for name in ("item", "branch", "commit")})
    state["ready"] = keep
    if not stack:
        state["train"] = None
        print("No branch is ready, so no train was started.")
        return
    state["train"] = {"session": session, "since": now(), "stack": stack}
    print("You drive the train. Stack these on %s, in this order:" % project.target)
    for entry in stack:
        print("  %(item)s  %(branch)s  %(commit)s" % entry)


def report_merged(done):
    for entry in done:
        print("Merged: %s. It can be finished now (finish-item)." % who(entry))


def leave_out(state, item, why):
    entry = next((e for e in state["ready"] if e["item"] == item), None)
    if entry is None:
        raise Refused("%s is not ready, so it can't be left out." % item)
    state["ready"].remove(entry)
    state["out"][item] = {"why": why, "at": now(), "session": entry.get("session", "")}
    if state["train"]:
        state["train"]["stack"] = [e for e in state["train"]["stack"] if e["item"] != item]
    print("%s is out of the train: %s\nTell it so%s, and comment on the item." % (
        item, why, " (session %s)" % entry["session"] if entry.get("session") else ""))


def end(project, state):
    report_merged(settle(project, state))
    state["train"] = None
    print("The train has ended.")
    if state["ready"]:
        print("Still ready: %s. Unless work is paused, start again." % ", ".join(e["item"] for e in state["ready"]))


def describe(project, state, item):
    if not project.on:
        print("The merge train is off in this project.")
        return
    if item:
        entry = next((e for e in state["ready"] if e["item"] == item), None)
        gone = next((e for e in reversed(state["merged"]) if e["item"] == item), None)
        if entry and project.merged(entry["commit"]) or gone and not entry and item not in state["out"]:
            print("%s is merged into %s." % (item, project.target))
        elif entry:
            print("%s is ready since %s and waits for the train." % (item, entry["since"]))
        elif item in state["out"]:
            print("%s was left out of a train at %s: %s" % (item, state["out"][item]["at"], state["out"][item]["why"]))
        else:
            print("%s is not ready." % item)
        return
    if state["train"]:
        print("A train is running%s with %s." % (by(state["train"]), ", ".join(
            e["item"] for e in state["train"]["stack"]) or "no branches"))
    else:
        print("No train is running.")
    for entry in state["ready"]:
        note = ""
        if project.merged(entry["commit"]):
            note = ", and already merged"
        elif project.tip(entry["branch"]) != entry["commit"]:
            note = ", but its branch has changed since"
        print("- %s is ready since %s%s." % (who(entry), entry["since"], note))
    for name in sorted(state["out"]):
        print("- %s was left out at %s: %s" % (name, state["out"][name]["at"], state["out"][name]["why"]))
    if state["merged"]:
        print("Merged lately: %s." % ", ".join(e["item"] for e in state["merged"][-10:]))


def main(argv=None):
    parser = argparse.ArgumentParser(prog="train_state.py", description=__doc__.split("\n")[0])
    parser.add_argument("--cwd", default=os.getcwd(), help="a folder in the repository")
    sub = parser.add_subparsers(dest="command", required=True)
    for name in ("status", "ready", "withdraw"):
        sub.add_parser(name).add_argument("item", nargs="?")
    sub.choices["status"].add_argument("--json", action="store_true")
    sub.choices["ready"].add_argument("--session", default="", help="the item session's id")
    p = sub.add_parser("start")
    p.add_argument("--session", default="", help="the id of the chat that drives the train")
    p.add_argument("--take-over", action="store_true", help="the chat that drove the train is gone")
    p = sub.add_parser("out")
    p.add_argument("item")
    p.add_argument("--why", required=True)
    sub.add_parser("end")
    args = parser.parse_args(argv)
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    if store_path(args.cwd) is None:
        sys.stderr.write("Not in a Git repository: %s\n" % args.cwd)
        return 2
    project = Project(args.cwd)
    item = getattr(args, "item", None)
    item = (item_of(item, project.key) or item.upper()) if item else None
    try:
        if args.command == "status":
            state = load(args.cwd)
            if args.json:
                print(json.dumps(state, indent=2, sort_keys=True))
            else:
                describe(project, state, item)
            return 0
        if not project.on:
            raise Refused('This project has no merge train ("Merge train: on" is not in its Workflow settings).')
        with editing(args.cwd) as state:
            if args.command == "ready":
                ready(project, state, item, args.session)
            elif args.command == "withdraw":
                item = item or item_of(current_branch(args.cwd), project.key)
                state["ready"] = [e for e in state["ready"] if e["item"] != item]
                print("%s is not ready any more." % item)
            elif args.command == "start":
                start(project, state, args.session, args.take_over)
            elif args.command == "out":
                leave_out(state, item, args.why)
            else:
                end(project, state)
        return 0
    except (Refused, RuntimeError) as error:
        sys.stderr.write("%s\n" % error)
        return 1


if __name__ == "__main__":
    sys.exit(main())
