"""The merge train's state: which branches are ready, and which chat drives the train.

Used only in projects whose Workflow settings say "Merge train: on" (merge-train skill).
The state lives next to the pause state, in the repository's shared Git folder, so every
worktree sees the same list and nothing in it is ever committed:

    {
      "ready":   [{"item", "branch", "commit", "since", "session"}, ...]   oldest first
      "train":   null, or {"id", "session", "since", "integration",
                  "stack": the entries it still wants, "taken": all it began with,
                  "merged": [...], "out": [...]}
      "out":     {"DRY-13": {"why", "at", "session", "commit"}}   left out of a train
      "blocked": null, or {"by": ["DRY-20", ...]}   items that repair the integration branch
                 or {"why": ...}                     a push that the remote refused
      "merged":  the last few merged entries
    }

The file only says who waits. What is merged is read from Git every time: a branch is
merged when its commit is in origin/<integration branch>. So a crash loses nothing.

    python train_state.py status [KEY-12] [--json]
    python train_state.py ready [KEY-12] [--session ID]     from the item's worktree
    python train_state.py withdraw [KEY-12]
    python train_state.py start [--session ID] [--take-over TRAIN] [--anyway]
    python train_state.py out KEY-13 --why TEXT --train TRAIN
    python train_state.py push COMMIT --tested COMMIT --train TRAIN
    python train_state.py end --train TRAIN [--blocked-by KEY-20]

TRAIN is the id that start gave, so that a chat whose train was taken over can't
push or end the one that replaced it.

Exit codes: 0 done, 1 refused (the reason is on stderr), 2 not a Git repository,
3 not pushed because the integration branch moved.
"""

import argparse
import contextlib
import io
import json
import os
import re
import secrets
import shutil
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import pause_state  # noqa: E402
from pause_state import FOLDER, _locked, _read, _save, current_branch, git_dirs, item_of, now  # noqa: E402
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
    if isinstance(train, dict) and entries(train.get("taken")) and isinstance(train.get("id"), str):
        train = dict(train, **{name: entries(train.get(name)) for name in ("stack", "taken", "merged", "out")})
    else:
        train = None
    return {
        "ready": entries(saved.get("ready")),
        "train": train,
        "out": {k: v for k, v in out.items() if isinstance(v, dict)} if isinstance(out, dict) else {},
        "blocked": blocked if isinstance(blocked, dict) and (
            blocked.get("why") or isinstance(blocked.get("by"), list) and blocked["by"]) else None,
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
        _save(path, state)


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

    def fetch(self):
        """Ask the remote what is new. Never while the state is locked: it can take long."""
        ok, _, error = self.git("fetch", "origin")
        if not ok:
            raise Refused("The remote can't be reached, so nothing was done. Try again later.\n%s" % error)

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
    return " (%s) since %s, %s" % (train["id"], train.get("since", "?"), "in session " + train["session"] if train.get("session")
                              else "in a chat that did not give its session id")


def settle(project, state):
    """Move branches that are in the integration branch to merged; return them."""
    known = {e["commit"] for e in state["merged"]}
    done = []
    for entry in state["ready"] + (state["train"]["taken"] if state["train"] else []):
        if entry["commit"] not in known and project.merged(entry["commit"]):
            known.add(entry["commit"])
            done.append(entry)
    state["ready"] = [e for e in state["ready"] if e["commit"] not in known]
    state["merged"] = (state["merged"] + [dict(e, at=now()) for e in done])[-KEEP_MERGED:]
    state["out"] = {i: left for i, left in state["out"].items()
                    if not (left.get("commit") and project.merged(left["commit"]))}
    if state["train"]:
        state["train"]["merged"] += done
    fixes = (state["blocked"] or {}).get("by")
    if fixes:
        fixes = [i for i in fixes if all(e["item"] != i for e in done)]
        state["blocked"] = {"by": fixes} if fixes else None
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
    blocked = state["blocked"] or {}
    lift = "If that is no longer so: start --anyway"
    if blocked.get("why"):
        return [], ["The remote refused the last push, and would again until the owner changes something:\n%s\n%s"
                    % (blocked["why"], lift)]
    stack, notes, fixes = [], [], blocked.get("by") or []
    for entry in state["ready"]:
        tip = project.tip(entry["branch"])
        under = [i for i, left in state["out"].items() if left.get("commit") and project.has(entry["commit"], left["commit"])
                 and not project.merged(left["commit"])]
        if tip is None:
            notes.append("%s: its branch %s is gone." % (entry["item"], entry["branch"]))
        elif tip != entry["commit"]:
            notes.append("%s has new commits since it was ready. Its session must run ready again." % who(entry))
        elif project.paused(entry["item"]):
            notes.append("%s is paused." % entry["item"])
        elif under:
            notes.append("%s is built on %s, which was left out." % (who(entry), " and ".join(under)))
        elif not fixes or entry["item"] in fixes:
            stack.append(entry)
    if fixes:
        one = len(fixes) == 1
        notes.append("%s fails its own tests, so nothing else goes in until %s %s merged. %s" % (
            project.target, " and ".join(fixes), "is" if one else "are", lift))
        if len(stack) < len(fixes):
            stack = []  # a part of the fixes would only be red again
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
    if any(e["item"] == mine and e["commit"] == commit for e in state["ready"]):
        print("%s was already ready at %s." % (mine, commit[:10]))
        return
    state["ready"] = [e for e in state["ready"] if e["item"] != mine]
    drop(project, state, mine)
    state["ready"].append({"item": mine, "branch": branch, "commit": commit, "since": now(), "session": session})
    state["out"].pop(mine, None)
    print("%s is ready at %s." % (mine, commit[:10]))
    if state["train"]:
        print("A train is running%s. It looks for more ready branches before it stops.\nIf a coordinator started "
              "you, end your turn. Otherwise check that this chat still works. If it is gone, drive the train "
              "yourself: start --take-over %s" % (by(state["train"]), state["train"]["id"]))
    else:
        print("No train is running.")


def withdraw(project, state, item):
    item = item or item_of(current_branch(project.cwd), project.key)
    if not item:
        raise Refused("Say which item: withdraw %s-<number>" % (project.key or "KEY"))
    entry = next((e for e in state["ready"] if e["item"] == item), None)
    if entry and project.merged(entry["commit"]):
        raise Refused("%s is already merged, so it can't be withdrawn. Undo it with a new item." % item)
    known = bool(entry) or item in state["out"]
    state["ready"] = [e for e in state["ready"] if e["item"] != item]
    state["out"].pop(item, None)
    print("%s is not ready any more." % item if known else "%s was not ready." % item)
    drop(project, state, item)


def drop(project, state, item):
    """Take an item out of a running train, whose stack is then no longer good."""
    train = state["train"]
    if train and any(e["item"] == item and not project.merged(e["commit"]) for e in train["stack"]):
        train["stack"] = [e for e in train["stack"] if e["item"] != item]
        if train.get("pushing"):
            print("The train that is running%s is pushing its stack right now, so it may be too late for %s. Look "
                  "again with status." % (by(train), item))
            return
        print("The train that is running%s had this branch of %s in its stack. It can't push that any more and has "
              "to stack again without it. Tell it so." % (by(train), item))


def start(project, state, session, take_over, anyway):
    """Return the exit code: a refusal must not undo what was found out before it."""
    old = state["train"]
    if old and take_over != old["id"]:
        raise Refused("A train is running%s. Leave it alone: it looks for more ready branches before it stops. "
                      "Only if that chat is gone, use: start --take-over %s" % (by(old), old["id"]))
    found = settle(project, state)
    done, left = (old["merged"], old["out"]) if old else (found, [])  # a chat that died told nobody
    state["train"] = None
    if anyway:
        state["blocked"] = None
    stack, notes = startable(project, state)
    report_merged(project, done)
    report_out(left)
    state["ready"] = [e for e in state["ready"] if project.tip(e["branch"])]
    if not stack and (project.paused() or state["blocked"]):
        sys.stderr.write("\n".join(notes) + "\n")
        return 1
    for note in notes:
        print(note)
    if not stack:
        print("No branch can go in now, so no train was started.")
        return 0
    state["train"] = {"id": secrets.token_hex(2), "session": session, "since": now(), "stack": list(stack),
                      "integration": project.integration, "taken": list(stack), "merged": done, "out": left}
    print("You drive train %s. Name it in push, out and end: --train %s\nStack these on %s, in this order:" % (
        state["train"]["id"], state["train"]["id"], project.target))
    show_stack(project, state)
    overlaps(project, stack)
    return 0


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


def driven(state, train):
    """The running train, if it is the one the caller drives."""
    if not state["train"]:
        raise Refused("No train is running. Take it first: start")
    if state["train"]["id"] != train:
        raise Refused("Train %s is not running any more: another chat took over with train %s. Stop, and change "
                      "nothing in its worktree." % (train, state["train"]["id"]))
    return state["train"]


def leave_out(state, item, why, train):
    train = driven(state, train)
    entry = next((e for e in state["ready"] if e["item"] == item), None)
    if entry is None:
        raise Refused("%s is not ready, so there is nothing to leave out." % item)
    if entry not in train["stack"]:
        raise Refused("%s is not in this train any more: its session made a newer commit ready. Stack again without "
                      "it; the next train takes the new one." % item)
    state["ready"].remove(entry)
    state["out"][item] = {"why": why, "at": now(), "session": entry.get("session", ""), "commit": entry["commit"]}
    train["stack"] = [e for e in train["stack"] if e["item"] != item]
    train["out"].append(dict(entry, why=why))
    print("%s is out of the train: %s" % (who(entry), why))


def check_stack(project, state, name, tested, train):
    """Return (the commit, the items in it) if this stack may be pushed now."""
    train = driven(state, train)
    if train.get("integration", project.integration) != project.integration:
        raise Refused("This train is for %s, but AGENTS.md in %s names %s. Run it in the train's worktree." % (
            train["integration"], project.cwd, project.integration))
    project.pauses = pause_state.load(project.cwd)
    if project.paused():
        raise Refused("The project is paused (pause-work). Push nothing. End the train: the branches stay ready.")
    commit, passed = project.commit(name), project.commit(tested)
    for given, found in ((name, commit), (tested, passed)):
        if not found:
            raise Refused("%s is not a commit here." % given)
    if not project.has(commit, project.target):
        raise Moved(MOVED % (project.target, passed))
    inside = [e for e in train["taken"] if project.has(commit, e["commit"]) and not project.merged(e["commit"])]
    if not inside:
        raise Refused("%s holds none of the branches of this train." % name)
    for entry in inside:
        if entry not in train["stack"]:
            above = [e["item"] for e in train["stack"] if project.has(e["commit"], entry["commit"])]
            raise Refused("%s was withdrawn or left out, but is in this stack. Stack again without it, and test.%s" % (
                entry["item"], " %s is built on it, so leave that out too." % " and ".join(above) if above else ""))
        if project.paused(entry["item"]):
            raise Refused("%s is paused, but is in this stack. Stack again without it, and test." % entry["item"])
    extra = project.git("rev-list", "--no-merges", commit, "^" + project.target, *["^" + e["commit"] for e in inside])[1]
    if extra:
        raise Refused("The stack has commits that belong to none of its branches: %s" % " ".join(extra.split()[:5]))
    differ = project.tested(project.files(passed, commit))
    if differ:
        raise Refused("The old test run doesn't count: this stack differs from the tested one in %s. Run the full "
                      "tests on it, and then name it as the tested one." % ", ".join(differ[:10]))
    return commit, [e["item"] for e in inside]


MOVED = ("Not pushed: %s has moved. Stack the same branches on it again. Then try\n  push <new commit> --tested %s\n"
         "which says whether the test run still counts.")


def push(project, name, tested, train):
    """Push a stack, unless something in it must not go in. The state is not locked meanwhile."""
    project.fetch()
    with editing(project.cwd) as state:
        commit, items = check_stack(project, state, name, tested, train)
        state["train"]["pushing"] = commit
    before = project.commit(project.target)
    ok, _, error = project.git("push", "origin", "%s:refs/heads/%s" % (commit, project.integration))
    late = ""
    try:
        with editing(project.cwd) as state:
            if state["train"]:
                state["train"].pop("pushing", None)
            settle(project, state)
    except RuntimeError as busy:
        late = "\nThe list of ready branches could not be updated (%s). end does that." % busy
    if not ok:
        project.fetch()
        if project.commit(project.target) != before:
            raise Moved(MOVED % (project.target, project.commit(tested)))
        with editing(project.cwd) as state:
            state["blocked"] = {"why": error}
        raise Refused("The push was refused, by the remote or by a Git hook here:\n%s\nTrying again won't help. End "
                      "the train and tell the owner. No train starts until then." % error)
    print("Pushed %s to %s with %s.%s" % (commit[:10], project.integration, ", ".join(items), late))


def end(project, state, train, blocked_by):
    if state["train"]:
        train = driven(state, train)
        settle(project, state)
        report_merged(project, train["merged"])
        report_out(train["out"])
    else:
        report_merged(project, settle(project, state))
    state["train"] = None
    if blocked_by:
        fixes = (state["blocked"] or {}).get("by") or []
        state["blocked"] = {"by": fixes + [i for i in [blocked_by] if i not in fixes]}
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


def parse(argv):
    parser = argparse.ArgumentParser(prog="train_state.py", description=__doc__.split("\n")[0])
    parser.add_argument("--cwd", default=os.getcwd(), help="a folder in the repository")
    sub = parser.add_subparsers(dest="command", required=True)
    for name in ("status", "ready", "withdraw", "start", "out", "push", "end"):
        sub.add_parser(name)
    for name in ("status", "ready", "withdraw"):
        sub.choices[name].add_argument("item", nargs="?")
    for name in ("ready", "start"):
        sub.choices[name].add_argument("--session", default="", help="your session id")
    for name in ("out", "push"):
        sub.choices[name].add_argument("--train", required=True, help="the id that start gave")
    sub.choices["status"].add_argument("--json", action="store_true")
    sub.choices["start"].add_argument("--take-over", metavar="TRAIN", help="the chat that drove this train is gone")
    sub.choices["start"].add_argument("--anyway", action="store_true", help="what blocked the trains is repaired")
    sub.choices["out"].add_argument("item")
    sub.choices["out"].add_argument("--why", required=True)
    sub.choices["push"].add_argument("commit", help="the stack to push")
    sub.choices["push"].add_argument("--tested", required=True, metavar="COMMIT", help="the stack that passed all tests")
    sub.choices["end"].add_argument("--train", default="", help="the id that start gave")
    sub.choices["end"].add_argument("--blocked-by", metavar="ITEM",
                                    help="the integration branch fails its own tests until this item is merged")
    return parser.parse_args(argv)


def run(project, args):
    def named(text):
        return (item_of(text, project.key) or text.upper()) if text else None

    if args.command == "status":
        state = load(project.cwd)
        if args.json:
            print(json.dumps(state, indent=2, sort_keys=True))
        else:
            describe(project, state, named(args.item))
        return 0
    if not project.on and args.command in ("ready", "start", "push"):
        raise Refused(OFF)
    if args.command == "push":
        push(project, args.commit, args.tested, args.train)
        return 0
    if args.command == "start":
        project.fetch()
    if args.command == "end":
        try:
            project.fetch()
        except Refused:
            print("The remote can't be reached, so the next start looks again for what is merged.")
    with editing(project.cwd) as state:
        if args.command == "ready":
            ready(project, state, named(args.item), args.session)
        elif args.command == "withdraw":
            withdraw(project, state, named(args.item))
        elif args.command == "start":
            return start(project, state, args.session, args.take_over, args.anyway)
        elif args.command == "out":
            leave_out(state, named(args.item), args.why, args.train)
        else:
            end(project, state, args.train, named(args.blocked_by))
    return 0


def main(argv=None):
    args = parse(argv)
    for stream in (sys.stdout, sys.stderr):
        if hasattr(stream, "reconfigure"):
            stream.reconfigure(encoding="utf-8")
    # Print only after the state is saved: whoever reads this may stop early.
    text, code, problem = io.StringIO(), 0, ""
    try:
        if store_path(args.cwd) is None:
            sys.stderr.write("Not in a Git repository: %s\n" % args.cwd)
            return 2
        with contextlib.redirect_stdout(text):
            code = run(Project(args.cwd), args)
    except (Refused, RuntimeError) as error:
        code, problem = 3 if isinstance(error, Moved) else 1, "%s\n" % error
        if not isinstance(error, Refused):
            text = io.StringIO()  # nothing was saved, so nothing of it is true
    with contextlib.suppress(OSError):
        sys.stdout.write(text.getvalue())
        sys.stdout.flush()
    sys.stderr.write(problem)
    return code


if __name__ == "__main__":
    sys.exit(main())
