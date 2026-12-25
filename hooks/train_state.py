"""The merge train's state: which branches are ready, and which chat drives the train.

Used only in projects whose Workflow settings say "Merge train: on" (merge-train skill).
The state lives next to the pause state, in the repository's shared Git folder, so every
worktree sees the same list and nothing in it is ever committed:

    {
      "ready":   [{"item", "branch", "commit", "since", "session"}, ...]   oldest first
      "train":   null, or {"session", "since",
                  "stack": the entries it still wants, "taken": all it began with,
                  "merged": [...], "out": [...]}
      "out":     {"DRY-13": {"why", "at", "session", "commit"}}   left out of a train
      "blocked": null, or {"by": "DRY-20", "at"}   the integration branch fails its own tests
      "merged":  the last few merged entries
    }

The file only says who waits. What is merged is read from Git every time: a branch is
merged when its commit is in origin/<integration branch>. So a crash loses nothing.

    python train_state.py status [KEY-12] [--json]
    python train_state.py ready [KEY-12] [--session ID]     from the item's worktree
    python train_state.py withdraw [KEY-12]
    python train_state.py start [--session ID] [--take-over] [--anyway]
    python train_state.py out KEY-13 --why TEXT
    python train_state.py push COMMIT [--tested COMMIT]
    python train_state.py end [--blocked-by KEY-20]

Exit codes: 0 done, 1 refused (the reason is on stderr), 2 not a Git repository,
3 not pushed because the integration branch moved.
"""

import argparse
import contextlib
import json
import os
import re
import shutil
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import pause_state  # noqa: E402
from pause_state import FOLDER, _locked, _read, current_branch, git_dirs, item_of, now  # noqa: E402
from workflow_settings import integration_branch, load_settings, merge_train, no_test_run, plane_key  # noqa: E402

FILE = "train.json"
KEEP_MERGED = 30
OFF = 'This project has no merge train ("Merge train: on" is not in its Workflow settings).'


class Refused(Exception):
    """The request can't be done now; the text says why and what to do."""


class Moved(Refused):
    """The integration branch has commits that the stack doesn't have."""


# --- The state file ---------------------------------------------------------------

def store_path(cwd):
    _git_dir, common = git_dirs(cwd)
    return None if common is None else os.path.join(common, FOLDER, FILE)


def entries(value):
    """The usable entries of a list that may be damaged."""
    return [e for e in value if isinstance(e, dict) and all(
        isinstance(e.get(k), str) and e[k] for k in ("item", "branch", "commit"))] if isinstance(value, list) else []


def load(cwd):
    path = store_path(cwd)
    text = _read(path)
    try:
        saved = json.loads(text) if text else {}
    except ValueError:
        saved = {}
        shutil.copyfile(path, path + ".broken")
        sys.stderr.write("%s was damaged; a copy is in %s.broken. Branches that were ready must run "
                         "ready again.\n" % (path, FILE))
    if not isinstance(saved, dict):
        saved = {}
    train, out, blocked = saved.get("train"), saved.get("out"), saved.get("blocked")
    if isinstance(train, dict) and entries(train.get("taken")):
        train = dict(train, **{name: entries(train.get(name)) for name in ("stack", "taken", "merged", "out")})
    else:
        train = None
    return {
        "ready": entries(saved.get("ready")),
        "train": train,
        "out": {k: v for k, v in out.items() if isinstance(v, dict)} if isinstance(out, dict) else {},
        "blocked": blocked if isinstance(blocked, dict) and blocked.get("by") else None,
        "merged": entries(saved.get("merged")),
    }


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


# --- What Git says ----------------------------------------------------------------

class Project:
    def __init__(self, cwd):
        settings, _root = load_settings(cwd)
        self.cwd = cwd
        self.settings = settings or {}
        self.on = merge_train(self.settings)
        self.key = plane_key(self.settings)
        self.integration = integration_branch(self.settings)
        self.target = "origin/" + self.integration
        self.pauses = pause_state.load(cwd)

    def git(self, *args):
        """Return (whether it worked, output, errors)."""
        done = subprocess.run(["git", "-C", self.cwd, "-c", "core.quotepath=off"] + list(args),
                              stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        return (done.returncode == 0, done.stdout.decode("utf-8", "replace").strip("\n"),
                done.stderr.decode("utf-8", "replace").strip())

    def commit(self, name):
        ok, commit, _ = self.git("rev-parse", "--verify", "--quiet", name + "^{commit}")
        return commit if ok else None

    def tip(self, branch):
        return self.commit("refs/heads/" + branch)

    def has(self, commit, part):
        return self.git("merge-base", "--is-ancestor", part, commit)[0]

    def merged(self, commit):
        return self.has(self.target, commit)

    def files(self, *between):
        """The files that differ, without those that need no test run."""
        _, out, _ = self.git("diff", "--name-only", "--no-renames", "-z", *between)
        return [f for f in out.split("\0") if f]

    def tested(self, files):
        """The files among these that need a test run."""
        return [f for f in files if not no_test_run(self.settings, [f])]

    def newer(self, entry):
        """Whether a merged branch has commits that are not merged."""
        tip = self.tip(entry["branch"])
        return tip is not None and tip != entry["commit"] and not self.merged(tip)

    def paused(self, item=None):
        return bool(pause_state.paused_entry(self.pauses, item)[0])


def who(entry):
    return "%s (session %s)" % (entry["item"], entry["session"]) if entry.get("session") else entry["item"]


def by(train):
    return " since %s, %s" % (train.get("since", "?"), "in session " + train["session"] if train.get("session")
                              else "in a chat that did not give its session id")


def settle(project, state):
    """Move ready branches that are in the integration branch to merged; return them."""
    done = [e for e in state["ready"] if project.merged(e["commit"])]
    state["ready"] = [e for e in state["ready"] if e not in done]
    state["merged"] = (state["merged"] + [dict(e, at=now()) for e in done])[-KEEP_MERGED:]
    if state["train"]:
        state["train"]["merged"] += done
    if state["blocked"] and any(e["item"] == state["blocked"]["by"] for e in done):
        state["blocked"] = None
    return done


def report_merged(project, done):
    for entry in done:
        print("Merged: %s. %s" % (who(entry), (
            "But its branch has newer commits that are not merged: it must run ready again."
            if project.newer(entry) else "It can be finished now (finish-item).")))


def report_out(left):
    for entry in left:
        print("Left out: %s: %s. Tell it, and comment on the item." % (who(entry), entry.get("why", "")))


def startable(project, state):
    """Return (the entries a train can stack now, why each other one can't)."""
    if project.paused():
        return [], ["The project is paused (pause-work), so no train starts until the owner resumes it."]
    stack, notes, fix = [], [], (state["blocked"] or {}).get("by")
    if fix:
        notes.append("%s fails its own tests, so nothing else goes in until %s is merged." % (project.target, fix))
    for entry in state["ready"]:
        tip = project.tip(entry["branch"])
        if tip is None:
            notes.append("%s: its branch %s is gone." % (entry["item"], entry["branch"]))
        elif tip != entry["commit"]:
            notes.append("%s has new commits since it was ready. Its session must run ready again." % who(entry))
        elif project.paused(entry["item"]):
            notes.append("%s is paused." % entry["item"])
        elif not fix or fix == entry["item"]:
            stack.append(entry)
    return stack, notes


# --- Commands -----------------------------------------------------------------------

def ready(project, state, item, session):
    if not project.on:
        raise Refused(OFF)
    branch = current_branch(project.cwd)
    if not branch:
        raise Refused("This worktree is on no branch. Finish a rebase first, or go to the item's worktree.")
    if branch in (project.integration, "main"):
        raise Refused("This is the integration branch. Run it in the item's worktree.")
    mine = item_of(branch, project.key)
    if not mine and not item:
        found = re.match(r"\[(%s-\d+)\]" % re.escape(project.key), project.git("log", "-1", "--format=%s")[1], re.I)
        raise Refused("The branch %s is not named after an item. Say which one it is for: ready %s" % (
            branch, found.group(1).upper() if found else project.key + "-<number>"))
    if mine and item and item != mine:
        raise Refused("This worktree is for %s, not %s." % (mine, item))
    mine = mine or item
    if project.git("status", "--porcelain")[1]:
        raise Refused("Some changes are not committed. Commit or remove them first.")
    commit = project.tip(branch)
    left = state["out"].get(mine)
    if left and left.get("commit") == commit:
        raise Refused("%s was left out of a train at this same commit: %s\nRebase or fix it first. If it was left "
                      "out by mistake, run withdraw and then ready." % (mine, left.get("why", "")))
    if not project.has(commit, project.target):
        raise Refused("%s has moved on. Rebase on it first (merge-branch, step 2), then try again." % project.target)
    files = project.files(project.target, commit)
    if not files:
        raise Refused("%s has nothing to merge." % branch)
    if not project.tested(files):
        raise Refused("%s changes only files that need no test run, so it needs no train. Push it yourself "
                      "(merge-branch, step 4)." % branch)
    state["ready"] = [e for e in state["ready"] if e["item"] != mine]
    state["ready"].append({"item": mine, "branch": branch, "commit": commit, "since": now(), "session": session})
    state["out"].pop(mine, None)
    print("%s is ready at %s." % (mine, commit[:10]))
    if state["train"]:
        print("A train is running%s. It looks for more ready branches before it stops.\nIf a coordinator started "
              "you, end your turn. Otherwise check that this chat still works. If it is gone, drive the train "
              "yourself: start --take-over" % by(state["train"]))
    else:
        print("No train is running.")


def withdraw(project, state, item):
    item = item or item_of(current_branch(project.cwd), project.key)
    if not item:
        raise Refused("Say which item: withdraw %s-<number>" % (project.key or "KEY"))
    known = item in state["out"] or any(e["item"] == item for e in state["ready"])
    state["ready"] = [e for e in state["ready"] if e["item"] != item]
    state["out"].pop(item, None)
    print("%s is not ready any more." % item if known else "%s was not ready." % item)
    if state["train"] and any(e["item"] == item for e in state["train"]["stack"]):
        state["train"]["stack"] = [e for e in state["train"]["stack"] if e["item"] != item]
        print("The train that is running%s has %s in its stack. It can't push that stack now, and has to stack "
              "again without it. Tell it so." % (by(state["train"]), item))


def start(project, state, session, take_over, anyway):
    if not project.on:
        raise Refused(OFF)
    if state["train"] and not take_over:
        raise Refused("A train is running%s. Leave it alone: it looks for more ready branches before it stops. "
                      "Only if that chat is gone, use: start --take-over" % by(state["train"]))
    old, state["train"] = state["train"] or {}, None
    project.git("fetch", "origin")
    done = old.get("merged", []) + settle(project, state)  # a chat that died told nobody
    if anyway:
        state["blocked"] = None
    stack, notes = startable(project, state)
    report_merged(project, done)
    report_out(old.get("out", []))
    for note in notes:
        print(note)
    state["ready"] = [e for e in state["ready"] if project.tip(e["branch"])]
    if not stack:
        if project.paused() or state["blocked"]:
            raise Refused("\n".join(notes))
        print("No branch can go in now, so no train was started.")
        return
    state["train"] = {"session": session, "since": now(), "stack": list(stack), "taken": list(stack),
                      "merged": done, "out": old.get("out", [])}
    print("You drive the train. Stack these on %s, in this order:" % project.target)
    show_stack(project, state)
    overlaps(project, stack)


def show_stack(project, state):
    for entry in state["train"]["stack"]:
        print("  %s  %s  %s%s" % (entry["item"], entry["branch"], entry["commit"],
                                  "  PAUSED, leave it out" if project.paused(entry["item"]) else ""))


def overlaps(project, stack):
    """Name the files that were changed on more than one side."""
    sides = {}
    for entry in stack:
        changed = project.tested(project.files("%s...%s" % (project.target, entry["commit"])))
        incoming = set(project.files("%s...%s" % (entry["commit"], project.target)))
        for name in changed:
            sides.setdefault(name, []).append(entry["item"])
            if name in incoming:
                sides[name].append(project.target)
    both = {name: list(dict.fromkeys(s)) for name, s in sides.items() if len(s) > 1}
    if both:
        print("Changed on more than one side, so have the merged result of these files reviewed:")
        for name in sorted(both)[:40]:
            print("  %s (%s)" % (name, ", ".join(both[name])))
        if len(both) > 40:
            print("  and %d more" % (len(both) - 40))


def leave_out(state, item, why):
    entry = next((e for e in state["ready"] if e["item"] == item), None)
    if entry is None:
        raise Refused("%s is not ready, so there is nothing to leave out." % item)
    state["ready"].remove(entry)
    state["out"][item] = {"why": why, "at": now(), "session": entry.get("session", ""), "commit": entry["commit"]}
    if state["train"]:
        state["train"]["stack"] = [e for e in state["train"]["stack"] if e["item"] != item]
        state["train"]["out"].append(dict(entry, why=why))
    print("%s is out of the train: %s" % (who(entry), why))


def push(project, state, name, tested):
    """Push a stack, unless something in it must not go in."""
    train = state["train"]
    if not train:
        raise Refused("No train is running. Take it first: start")
    if project.paused():
        raise Refused("The project is paused (pause-work). Push nothing. End the train: the branches stay ready.")
    commit = project.commit(name)
    if not commit:
        raise Refused("%s is not a commit here." % name)
    project.git("fetch", "origin")
    if not project.has(commit, project.target):
        raise Moved("Not pushed: %s has moved. Stack the same branches on it again. Then try\n  push <new commit> "
                    "--tested %s\nwhich says whether the test run still counts." % (project.target, commit))
    inside = [e for e in train["taken"] if project.has(commit, e["commit"]) and not project.merged(e["commit"])]
    if not inside:
        raise Refused("%s holds none of the branches of this train." % name)
    for entry in inside:
        if entry not in train["stack"]:
            raise Refused("%s was withdrawn or left out, but is in this stack. Stack again without it, and test."
                          % entry["item"])
        if project.paused(entry["item"]):
            raise Refused("%s is paused, but is in this stack. Stack again without it, and test." % entry["item"])
    extra = project.git("rev-list", "--no-merges", commit, "^" + project.target, *["^" + e["commit"] for e in inside])[1]
    if extra:
        raise Refused("The stack has commits that belong to none of its branches: %s" % " ".join(extra.split()[:5]))
    if tested:
        differ = project.tested(project.files(tested, commit)) if project.commit(tested) else [tested]
        if differ:
            raise Refused("The old test run doesn't count: this stack differs from the tested one in %s. Run the "
                          "full tests on it, then push it without --tested." % ", ".join(differ[:10]))
    before = project.commit(project.target)
    ok, _, error = project.git("push", "origin", "%s:refs/heads/%s" % (commit, project.integration))
    if not ok:
        project.git("fetch", "origin")
        if project.commit(project.target) != before:
            raise Moved("Not pushed: %s has moved. Stack the same branches on it again. Then try\n  push <new commit> "
                        "--tested %s" % (project.target, commit))
        raise Refused("The remote refused the push:\n%s\nTrying again won't help. Tell the owner." % error)
    settle(project, state)
    print("Pushed %s to %s with %s." % (commit[:10], project.integration, ", ".join(e["item"] for e in inside)))


def end(project, state, session, blocked_by):
    train = state["train"]
    if train and session and train.get("session") and session != train["session"]:
        raise Refused("This train is driven%s, not by you." % by(train))
    project.git("fetch", "origin")
    done = settle(project, state)
    report_merged(project, train["merged"] if train else done)
    report_out(train["out"] if train else [])
    state["train"] = None
    if blocked_by:
        state["blocked"] = {"by": blocked_by, "at": now()}
    print("The train has ended.")
    can_start(project, state)


def can_start(project, state):
    stack, notes = startable(project, state)
    for note in notes:
        print(note)
    if stack and project.on:
        print("A train can start with %s." % ", ".join(e["item"] for e in stack))


def describe(project, state, item):
    if not project.on:
        print("The merge train is off in this project.")
    if item:
        describe_item(project, state, item)
        return
    if state["train"]:
        print("A train is running%s:" % by(state["train"]))
        show_stack(project, state)
        if project.paused():
            print("The project is paused, so it must not push.")
    elif project.on:
        print("No train is running.")
    for entry in state["ready"]:
        print("- %s is ready since %s%s." % (who(entry), entry.get("since", "?"),
                                             ", and already merged" if project.merged(entry["commit"]) else ""))
    for name in sorted(state["out"]):
        print("- %s was left out at %s: %s" % (name, state["out"][name].get("at", "?"), state["out"][name].get("why", "")))
    if state["merged"]:
        print("Merged lately: %s." % ", ".join(e["item"] for e in state["merged"][-10:]))
    if not state["train"]:
        can_start(project, state)


def describe_item(project, state, item):
    waiting = next((e for e in state["ready"] if e["item"] == item), None)
    gone = next((e for e in reversed(state["merged"]) if e["item"] == item), None)
    entry = waiting or gone
    if item in state["out"] and not waiting:
        left = state["out"][item]
        print("%s was left out of a train at %s: %s" % (item, left.get("at", "?"), left.get("why", "")))
    elif entry and project.merged(entry["commit"]):
        print("%s is merged into %s%s." % (item, project.target, (
            ", but its branch has newer commits that are not" if project.newer(entry) else "")))
    elif waiting:
        print("%s is ready since %s and waits for the train." % (item, waiting.get("since", "?")))
    else:
        print("%s is not ready." % item)


def main(argv=None):
    parser = argparse.ArgumentParser(prog="train_state.py", description=__doc__.split("\n")[0])
    parser.add_argument("--cwd", default=os.getcwd(), help="a folder in the repository")
    sub = parser.add_subparsers(dest="command", required=True)
    for name in ("status", "ready", "withdraw"):
        sub.add_parser(name).add_argument("item", nargs="?")
    sub.choices["status"].add_argument("--json", action="store_true")
    for name in ("start", "end"):
        sub.add_parser(name)
    for name in ("ready", "start", "end"):
        sub.choices[name].add_argument("--session", default="", help="your session id")
    sub.choices["start"].add_argument("--take-over", action="store_true", help="the chat that drove the train is gone")
    sub.choices["start"].add_argument("--anyway", action="store_true",
                                      help="the integration branch passes its tests again")
    sub.choices["end"].add_argument("--blocked-by", metavar="ITEM",
                                    help="the integration branch fails its own tests until this item is merged")
    p = sub.add_parser("out")
    p.add_argument("item")
    p.add_argument("--why", required=True)
    p = sub.add_parser("push")
    p.add_argument("commit", help="the stack that passed all tests")
    p.add_argument("--tested", metavar="COMMIT", help="the stack that was tested, if this one was not")
    args = parser.parse_args(argv)
    for stream in (sys.stdout, sys.stderr):
        if hasattr(stream, "reconfigure"):
            stream.reconfigure(encoding="utf-8")
    if store_path(args.cwd) is None:
        sys.stderr.write("Not in a Git repository: %s\n" % args.cwd)
        return 2
    project = Project(args.cwd)

    def named(text):
        return (item_of(text, project.key) or text.upper()) if text else None

    try:
        if args.command == "status":
            state = load(args.cwd)
            if args.json:
                print(json.dumps(state, indent=2, sort_keys=True))
            else:
                describe(project, state, named(args.item))
            return 0
        if not project.on and args.command in ("ready", "start"):
            raise Refused(OFF)
        with editing(args.cwd) as state:
            if args.command == "ready":
                ready(project, state, named(args.item), args.session)
            elif args.command == "withdraw":
                withdraw(project, state, named(args.item))
            elif args.command == "start":
                start(project, state, args.session, args.take_over, args.anyway)
            elif args.command == "out":
                leave_out(state, named(args.item), args.why)
            elif args.command == "push":
                push(project, state, args.commit, args.tested)
            else:
                end(project, state, args.session, named(args.blocked_by))
        return 0
    except (Refused, RuntimeError) as error:
        sys.stderr.write("%s\n" % error)
        return 3 if isinstance(error, Moved) else 1


if __name__ == "__main__":
    sys.exit(main())
