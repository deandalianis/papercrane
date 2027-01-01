"""Updates of the plugin and of buildq that don't lose running work (update-workflow skill).

What must outlast a restart of the Claude app is kept in one file,
<Claude config>/dean-agent-workflow/update.json:

    {
      "checked": {"at": <seconds>, "parts": {"plugin": {"from", "to"}, "buildq": {...}}, "error"},
      "answer":  {"key": "buildq 1.5.0", "choice": "asked" | "later" | "skip", "until": <seconds>},
      "run":     null, or {"id", "since", "driver", "mode", "parts", "projects": [folder, ...],
                  "chats": [{"id", "title", "cwd", "role", "state", "item", "where"}, ...],
                  "installed": [...], "failed": {...}, "restart": bool, "app": <the app's process>}
    }

A chat's state is asked, stopped, finished, messaged, resumed, left (still paused by the
owner) or gone. Commands:

    python update_flow.py check [--force]
    python update_flow.py answer asked | later | skip
    python update_flow.py begin --chats FILE|- [--mode now|finish] [--driver ID]
    python update_flow.py mode now | finish
    python update_flow.py stopped --where TEXT [--item KEY-12] [--finished] [--chat ID]
    python update_flow.py wait [--minutes N]
    python update_flow.py install [buildq | plugin]
    python update_flow.py before-restart
    python update_flow.py restarted
    python update_flow.py next [--count N]
    python update_flow.py mark ID resumed | gone
    python update_flow.py end [--anyway]
    python update_flow.py status
"""

import argparse
import contextlib
import datetime
import io
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
import zipfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import pause_state  # noqa: E402
from pause_state import _locked, _read, _save  # noqa: E402
from update_notice import PLUGIN_NAME, installed_record, version_tuple  # noqa: E402
from workflow_settings import load_settings  # noqa: E402

PLUGIN_ID = PLUGIN_NAME + "@" + PLUGIN_NAME
CHECK_EVERY = 6 * 3600
QUIET = {"asked": 2 * 3600, "later": 24 * 3600, "skip": None}  # None: until a newer version
TOOL = os.path.abspath(__file__)


class Refused(Exception):
    """The command can't be done now; the text says why and what to do."""


# --- State -------------------------------------------------------------------------

def config_dir():
    return os.environ.get("CLAUDE_CONFIG_DIR") or os.path.join(os.path.expanduser("~"), ".claude")


def folder():
    return os.path.join(config_dir(), PLUGIN_NAME)


def path():
    return os.path.join(folder(), "update.json")


def load():
    state = {}
    with contextlib.suppress(ValueError):
        state = json.loads(_read(path()) or "{}")
    if not isinstance(state, dict):
        state = {}
    return {"checked": state.get("checked") or {}, "answer": state.get("answer") or {},
            "run": state.get("run")}


@contextlib.contextmanager
def editing():
    os.makedirs(folder(), exist_ok=True)
    with _locked(path()):
        state = load()
        yield state
        _save(path(), state)


def active(state):
    if not state["run"]:
        raise Refused("No update is going on.")
    return state["run"]


def find(run, chat):
    for entry in run["chats"]:
        if entry["id"] == chat:
            return entry
    raise Refused("%s is not one of the chats this update paused." % (chat or "This chat"))


# --- Which versions there are --------------------------------------------------------

def clone():
    return os.path.join(config_dir(), "plugins", "marketplaces", PLUGIN_NAME)


def git(*args, timeout=60, binary=False):
    """Run Git in the marketplace's clone; never ask for a password."""
    env = dict(os.environ, GIT_TERMINAL_PROMPT="0", GCM_INTERACTIVE="never")
    try:
        done = subprocess.run(["git", "-C", clone()] + list(args), stdin=subprocess.DEVNULL,
                              capture_output=True, timeout=timeout, env=env)
    except (OSError, subprocess.TimeoutExpired) as error:
        raise Refused("Git didn't answer: %s" % error)
    if done.returncode:
        raise Refused("Git failed: %s" % done.stderr.decode("utf-8", "replace").strip()[-300:])
    return done.stdout if binary else done.stdout.decode("utf-8", "replace")


def buildq_exe():
    base = os.environ.get("LOCALAPPDATA")
    exe = os.path.join(base, "buildq", "bin", "buildq.exe") if base else ""
    return exe if exe and os.path.isfile(exe) else shutil.which("buildq")


def buildq_version(exe):
    try:
        out = subprocess.run([exe, "version"], stdin=subprocess.DEVNULL, capture_output=True,
                             timeout=20).stdout.decode("utf-8", "replace")
    except (OSError, subprocess.TimeoutExpired):
        return None
    match = re.search(r"\d+(\.\d+)+", out)
    return match.group() if match else None


def newer():
    """Return the parts whose version on the marketplace's main is newer than the installed one."""
    parts = {}
    ours = installed_record(config_dir())[0]
    theirs = json.loads(git("show", "origin/main:.claude-plugin/plugin.json")).get("version")
    if version_tuple(ours) and version_tuple(theirs) and version_tuple(theirs) > version_tuple(ours):
        parts["plugin"] = {"from": ours, "to": theirs}
    exe = buildq_exe()
    if exe:
        ours = buildq_version(exe)
        match = re.search(r'const Version = "([^"]+)"',
                          git("show", "origin/main:buildq/internal/server/http.go"))
        theirs = match.group(1) if match else None
        if version_tuple(ours) and version_tuple(theirs) and version_tuple(theirs) > version_tuple(ours):
            parts["buildq"] = {"from": ours, "to": theirs}
    return parts


def check(force=False, timeout=60):
    """Look for newer versions, at most every CHECK_EVERY seconds; return the parts."""
    checked = load()["checked"]
    if not force and time.time() - checked.get("at", 0) < CHECK_EVERY:
        return checked.get("parts") or {}
    parts, problem = {}, ""
    try:
        git("fetch", "--quiet", "origin", "+main:refs/remotes/origin/main", timeout=timeout)
        parts = newer()
    except (Refused, ValueError) as error:
        problem = str(error)
    with editing() as state:
        state["checked"] = {"at": time.time(), "parts": parts, "error": problem}
    if problem and force:
        raise Refused("Could not look for updates. %s" % problem)
    return parts


def name(parts):
    return " and ".join("%s %s" % (k, parts[k]["to"]) for k in sorted(parts))


def answer(choice):
    with editing() as state:
        quiet = QUIET[choice]
        state["answer"] = {"key": name(state["checked"].get("parts") or {}), "choice": choice,
                           "until": time.time() + quiet if quiet else 0}


def offer(cwd):
    """The notice that there is an update to ask the owner about, or ""."""
    if load_settings(cwd)[0] is None:
        return ""
    state = load()
    if state["run"]:
        return ""
    parts = check(timeout=8)
    if not parts:
        return ""
    given = state["answer"]
    if given.get("key") == name(parts) and (given.get("choice") == "skip" or given.get("until", 0) > time.time()):
        return ""
    return OFFER.format(
        what="; ".join("%s %s (installed: %s)" % (k, v["to"], v["from"]) for k, v in sorted(parts.items())),
        tool=TOOL)


OFFER = """\
dean-agent-workflow: an update is ready: {what}.
If a coordinator or another chat started you, ignore this. Otherwise, at the end of this
turn, ask the owner with the update-workflow skill whether to pause the running work and
update. Run this first, so that no other chat asks too: python "{tool}" answer asked
"""


# --- Pausing -------------------------------------------------------------------------

def begin(chats, mode="now", driver="", parts=None):
    """Pause the projects of these chats and remember the chats. Return the run."""
    with editing() as state:
        if state["run"]:
            raise Refused("An update is already going on, since %s. See: status" % state["run"]["since"])
        parts = parts if parts is not None else state["checked"].get("parts") or {}
        if not parts:
            raise Refused("There is nothing to update. Run check --force first.")
        run = {"id": "update-" + datetime.datetime.now().strftime("%Y%m%d-%H%M%S"), "since": pause_state.now(),
               "driver": driver, "mode": mode, "parts": parts, "projects": [], "chats": [],
               "installed": [], "failed": {}, "restart": False, "app": ""}
        seen = {driver}
        for role in ("work", "coordinator"):
            for chat in chats:
                one = chat.get("id") if role == "work" else chat.get("startedBy")
                if not one or one in seen:
                    continue
                seen.add(one)
                run["chats"].append({
                    "id": one, "cwd": chat.get("cwd") or "", "role": role, "item": None, "where": "",
                    "title": chat.get("title") or "" if role == "work" else "coordinator",
                    "state": "asked" if role == "work" else "stopped"})
        # Kept before anything is paused, so that a crash can't leave a pause nobody knows.
        state["run"] = run
    projects = {}
    for chat in run["chats"]:
        with contextlib.suppress(RuntimeError, OSError):
            store = pause_state.store_path(chat["cwd"]) if chat["cwd"] else None
            if store and load_settings(chat["cwd"])[0] is not None:
                projects.setdefault(store, chat["cwd"])
    return set_mode(mode, list(projects.values()))


def set_mode(mode, projects=None):
    """Pause the projects in this way. Used again to change the way."""
    run = active(load())
    reason = "update to " + name(run["parts"])
    ours = [p for p in (run["projects"] if projects is None else projects)
            if pause_state.pause_for_update(p, run["id"], reason, mode)]
    with editing() as state:
        run = active(state)
        run["mode"], run["projects"] = mode, ours
        for chat in run["chats"]:
            # Someone who was finishing up has to be told to stop now.
            if chat["state"] == "asked":
                chat["mode"] = mode
    return run


STOP_NOW = """\
The owner chose to pause all work for an update ({what}), in the chat that sends this.
Finish the step you are in and stop at a safe point: never in the middle of a rebase, a
merge, a push or a half-written file. Don't wait for a long build. Commit what is done if you
work on a branch of your own. For a work item, follow pause-work, "Stopping at a safe point".
Then run this and end your turn:
  python "{tool}" stopped --where "<what is done, what comes next>"  (and --item KEY-12 for a work item)
You get a message when the work goes on. Start nothing new until then."""

FINISH = """\
The owner wants to update ({what}) once the running work is done. Finish the item or task you
are on as usual, with its review and merge, and start nothing new. If you have to wait for
the owner or for something that is not in progress, stop there. Then run this and end your turn:
  python "{tool}" stopped --finished --where "<what is done>"
Leave out --finished if something is left to do. Add --item KEY-12 for a work item."""


def stop_text(run):
    return (FINISH if run["mode"] == "finish" else STOP_NOW).format(what=name(run["parts"]), tool=TOOL)


def stopped(chat, where, item=None, finished=False):
    with editing() as state:
        entry = find(active(state), chat)
        entry.update(state="finished" if finished else "stopped", where=where, item=item)
        cwd = entry["cwd"]
    if item and not finished and cwd:
        # A project that is finishing up has no stopping points, and needs none.
        with contextlib.suppress(RuntimeError):
            pause_state.stopped(cwd, item, where, chat)


def waiting(run):
    return [c for c in run["chats"] if c["state"] == "asked"]


def wait(minutes, every=5):
    """Wait until every chat has stopped; return those that have not."""
    deadline = time.time() + minutes * 60
    while True:
        left = waiting(active(load()))
        if not left or time.time() >= deadline:
            return left
        time.sleep(min(every, max(0.1, deadline - time.time())))


# --- Installing ----------------------------------------------------------------------

def call(args, cwd=None, timeout=300):
    """Run a program; return its output, or raise Refused with the end of it."""
    try:
        done = subprocess.run(args, cwd=cwd, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                              stderr=subprocess.STDOUT, timeout=timeout)
    except (OSError, subprocess.TimeoutExpired) as error:
        raise Refused("%s didn't run: %s" % (os.path.basename(args[0]), error))
    text = done.stdout.decode("utf-8", "replace").strip()
    if done.returncode:
        raise Refused("%s failed (%d): %s" % (os.path.basename(args[0]), done.returncode, text[-600:]))
    return text


def install_buildq(version):
    """Build buildq from the marketplace's main and install it; go back if it doesn't work."""
    exe = buildq_exe()
    go = shutil.which("go")
    if not go:
        raise Refused("Go is needed to build buildq, and is not on the PATH.")
    os.makedirs(folder(), exist_ok=True)
    old = os.path.join(folder(), "buildq-before" + os.path.splitext(exe)[1])
    shutil.copy2(exe, old)
    with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as temp:
        with zipfile.ZipFile(io.BytesIO(git("archive", "--format=zip", "origin/main", "buildq", binary=True))) as z:
            z.extractall(temp)
        new = os.path.join(temp, "buildq-new" + os.path.splitext(exe)[1])
        call([go, "build", "-trimpath", "-ldflags", "-s -w", "-o", new, "."], cwd=os.path.join(temp, "buildq"),
             timeout=900)
        if buildq_version(new) != version:
            raise Refused("The new buildq says it is %s, not %s. Nothing was installed." % (
                buildq_version(new), version))
        try:
            # It waits for running builds, which may take as long as a build may.
            call([new, "install"], timeout=4 * 3600)
            if buildq_version(exe) != version:
                raise Refused("buildq is still %s after the install." % buildq_version(exe))
            call([exe, "status"], timeout=60)
        except Refused as error:
            try:
                call([old, "install"], timeout=4 * 3600)
            except Refused as worse:
                raise Refused("%s\nThe old buildq could not be put back either: %s\nIt is kept at %s" % (
                    error, worse, old))
            raise Refused("%s\nThe old buildq was put back." % error)


def claude_exe():
    exe = os.environ.get("CLAUDE_CODE_EXECPATH")
    return exe if exe and os.path.isfile(exe) else shutil.which("claude")


def records_path():
    return os.path.join(config_dir(), "plugins", "installed_plugins.json")


def plugin_record():
    """Which copy of the plugin is installed, as the app wrote it down."""
    data = json.loads(_read(records_path()) or "{}")
    plugins = data.get("plugins", data)
    return {k: v for k, v in plugins.items() if k.startswith(PLUGIN_NAME + "@")}


def restore_plugin(before):
    data = json.loads(_read(records_path()) or "{}")
    data.get("plugins", data).update(before)
    _save(records_path(), data)


def install_plugin(version):
    exe = claude_exe()
    if not exe:
        raise Refused("The Claude Code program was not found (CLAUDE_CODE_EXECPATH).")
    before = plugin_record()
    call([exe, "plugin", "marketplace", "update", PLUGIN_NAME])
    try:
        call([exe, "plugin", "update", PLUGIN_ID])
        found, where = installed_record(config_dir())
        if version_tuple(found) is None or version_tuple(found) < version_tuple(version):
            raise Refused("The plugin is still %s after the update." % found)
        try_rules(where)
    except Refused as error:
        restore_plugin(before)
        raise Refused("%s\nThe old plugin was put back." % error)


def try_rules(where):
    """Check that the new copy shows its rules in a project."""
    with tempfile.TemporaryDirectory() as project:
        os.mkdir(os.path.join(project, ".git"))
        with open(os.path.join(project, "AGENTS.md"), "w", encoding="utf-8") as f:
            f.write("## Workflow settings\n\n- Owner: o\n- Plane project: TRY\n- Test command: t\n")
        try:
            done = subprocess.run([sys.executable, os.path.join(where or "", "hooks", "session_start.py")],
                                  input=json.dumps({"cwd": project}).encode(), capture_output=True, timeout=60)
        except (OSError, subprocess.TimeoutExpired) as error:
            raise Refused("The new plugin's rules can't be shown: %s" % error)
        if done.returncode or b"TRY-<number>" not in done.stdout:
            raise Refused("The new plugin doesn't show its rules: %s" % done.stderr.decode("utf-8", "replace")[-300:])


INSTALL = {"buildq": install_buildq, "plugin": install_plugin}


def install(only=None):
    """Install what this update is for. Return (installed, {part: what went wrong})."""
    run = active(load())
    for part in ("buildq", "plugin"):  # the plugin last: it is what needs the restart
        if part not in run["parts"] or part in run["installed"] or only and part != only:
            continue
        problem = ""
        try:
            INSTALL[part](run["parts"][part]["to"])
        except (Refused, OSError, ValueError, zipfile.BadZipFile) as error:
            problem = str(error)
        with editing() as state:
            run = active(state)
            if problem:
                run["failed"][part] = problem
            else:
                run["failed"].pop(part, None)
                run["installed"].append(part)
                run["restart"] = run["restart"] or part == "plugin"
                state["checked"]["at"] = 0
    return run["installed"], run["failed"]


# --- The app's restart ------------------------------------------------------------------

APP = ("$p=[int]$env:CLAUDE_PID; $top=''; while($p){ $x=Get-CimInstance Win32_Process -Filter \"ProcessId=$p\"; "
       "if(!$x -or $x.Name -ne 'claude.exe'){break}; $top=\"$($x.ProcessId) $($x.CreationDate.ToString('o'))\"; "
       "$p=$x.ParentProcessId }; $top")


def app_instance():
    """Name the running Claude app, so that a restarted one is told apart; "" if unknown."""
    if os.name != "nt" or not os.environ.get("CLAUDE_PID"):
        return ""
    with contextlib.suppress(Refused):
        return call(["powershell", "-NoProfile", "-NonInteractive", "-Command", APP], timeout=60)
    return ""


def before_restart():
    app = app_instance()
    with editing() as state:
        active(state)["app"] = app
    return app


def restarted():
    """True or False, or None when it can't be told."""
    before, here = active(load())["app"], app_instance()
    return before != here if before and here else None


# --- Resuming -------------------------------------------------------------------------

CARRY_ON = """\
The update is done and the owner's pause is over, as the owner chose when it began.{news}
Carry on from where you stopped{where}. Check first that the files are as you left them
(git status). A build or a background task you had started may be gone: look before you wait for it."""

COORDINATE = """\
The update is done and the owner's pause is over, as the owner chose when it began.{news}
The chats it had stopped are told to carry on. Go through your wake steps (coordinate-items,
"On every wake"), and go on in keep-going mode if you were in it."""


def resume_projects():
    """Lift the pauses this update made; return the folders that someone else paused since."""
    run = active(load())
    return [p for p in run["projects"]
            if not pause_state.resume_after_update(p, run["id"]) and (pause_state.load(p).get("all"))]


def still_paused(chat):
    if not chat["cwd"]:
        return False
    return bool(pause_state.paused_entry(pause_state.load(chat["cwd"]), chat.get("item"))[0])


def news(run):
    _version, where = installed_record(config_dir())
    if "plugin" in run["installed"] and where:
        return ("\nThe workflow plugin is now %s. Read the skills you use again, from %s."
                % (run["parts"]["plugin"]["to"], os.path.join(where, "skills")))
    return ""


def next_chats(count):
    """Return the next chats to message, each with its text. Coordinators come last."""
    resume_projects()
    with editing() as state:
        run, out = active(state), []
        for chat in sorted(run["chats"], key=lambda c: c["role"] == "coordinator"):
            if len(out) == count:
                break
            if chat["state"] not in ("asked", "stopped"):
                continue
            if still_paused(chat):
                chat["state"] = "left"
                continue
            text = (COORDINATE if chat["role"] == "coordinator" else CARRY_ON).format(
                news=news(run), where=": " + chat["where"] if chat["where"] else "")
            chat["state"] = "messaged"
            out.append((chat, text))
    return out


def mark(chat, what):
    with editing() as state:
        find(active(state), chat)["state"] = what


def end(anyway=False):
    """Close the update. Return what the owner should hear about each chat."""
    lines = report(active(load()))
    with editing() as state:
        run = active(state)
        left = [c for c in run["chats"] if c["state"] in ("asked", "stopped", "messaged")]
        if left and not anyway:
            raise Refused("Not all chats go on yet. Message them (next) or mark them:\n%s" % "\n".join(
                "- %s  %s  %s" % (c["id"], c["state"], c["title"]) for c in left))
        still = resume_projects()
        state["run"] = None
    return lines + ["Still paused by the owner: %s" % p for p in still]


def report(run):
    lines = ["%s, since %s, mode %s: %s" % (run["id"], run["since"], run["mode"], name(run["parts"]))]
    if run["installed"]:
        lines.append("Installed: %s%s" % (", ".join(run["installed"]),
                                          ". The Claude app has to be restarted" if run["restart"] else ""))
    lines += ["Failed: %s: %s" % pair for pair in run["failed"].items()]
    lines += ["Paused: %s" % p for p in run["projects"]]
    for c in run["chats"]:
        lines.append("- %s  %s  %s%s%s" % (c["id"], c["state"], c["item"] + " " if c["item"] else "", c["title"],
                                           ": " + c["where"] if c["where"] else ""))
    return lines


# --- Command line ------------------------------------------------------------------------

def read_chats(source):
    text = sys.stdin.buffer.read().decode("utf-8-sig") if source == "-" else _read(source)
    try:
        chats = json.loads(text or "")
    except ValueError:
        chats = None
    if not isinstance(chats, list) or not all(isinstance(c, dict) and (c.get("id") or c.get("sessionId")) for c in chats):
        raise Refused('The chats must be a JSON list: [{"id", "title", "cwd", "startedBy"}, ...]')
    return [dict(c, id=c.get("id") or c["sessionId"]) for c in chats]


def main(argv=None):
    me = os.environ.get("CLAUDE_CODE_HOST_SESSION_ID", "")
    parser = argparse.ArgumentParser(prog="update_flow.py", description=__doc__.split("\n")[0])
    sub = parser.add_subparsers(dest="command", required=True)
    sub.add_parser("check").add_argument("--force", action="store_true")
    sub.add_parser("answer").add_argument("choice", choices=sorted(QUIET))
    p = sub.add_parser("begin")
    p.add_argument("--chats", required=True, help="a JSON file, or - for the standard input")
    p.add_argument("--mode", choices=("now", "finish"), default="now")
    p.add_argument("--driver", default=me)
    sub.add_parser("mode").add_argument("mode", choices=("now", "finish"))
    p = sub.add_parser("stopped")
    p.add_argument("--where", required=True)
    p.add_argument("--item")
    p.add_argument("--finished", action="store_true")
    p.add_argument("--chat", default=me)
    sub.add_parser("wait").add_argument("--minutes", type=float, default=15)
    sub.add_parser("install").add_argument("part", nargs="?", choices=sorted(INSTALL))
    for plain in ("before-restart", "restarted", "status"):
        sub.add_parser(plain)
    sub.add_parser("next").add_argument("--count", type=int, default=4)
    p = sub.add_parser("mark")
    p.add_argument("chat")
    p.add_argument("state", choices=("resumed", "gone"))
    sub.add_parser("end").add_argument("--anyway", action="store_true")
    args = parser.parse_args(argv)
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    try:
        return run_command(args)
    except (Refused, RuntimeError) as error:
        sys.stderr.write("%s\n" % error)
        return 1


def run_command(args):
    if args.command == "check":
        parts = check(args.force)
        print("\n".join("%s %s is ready (installed: %s)." % (k, v["to"], v["from"]) for k, v in sorted(parts.items()))
              or "Everything is up to date.")
    elif args.command == "answer":
        answer(args.choice)
    elif args.command in ("begin", "mode"):
        run = begin(read_chats(args.chats), args.mode, args.driver) if args.command == "begin" else set_mode(args.mode)
        print("\n".join(report(run)))
        if waiting(run):
            print("\nSend this to each chat that is \"asked\":\n\n" + stop_text(run))
    elif args.command == "stopped":
        stopped(args.chat, args.where, args.item, args.finished)
        print("Recorded.")
    elif args.command == "wait":
        left = wait(args.minutes)
        print("\n".join(["These have not stopped yet:"] + ["- %s  %s" % (c["id"], c["title"]) for c in left])
              if left else "Every chat has stopped.")
        return 3 if left else 0
    elif args.command == "install":
        installed, failed = install(args.part)
        print("Installed: %s" % (", ".join(installed) or "nothing"))
        for part, why in failed.items():
            print("Failed: %s: %s" % (part, why))
        if active(load())["restart"]:
            print("The Claude app has to be restarted for the new plugin.")
        return 1 if failed else 0
    elif args.command == "before-restart":
        print("Noted." if before_restart() else "This app can't be told apart from a restarted one.")
    elif args.command == "restarted":
        answer_ = restarted()
        print({True: "The app was restarted.", False: "The app was not restarted yet.",
               None: "It can't be told whether the app was restarted."}[answer_])
        return {True: 0, False: 3, None: 2}[answer_]
    elif args.command == "next":
        for chat, text in next_chats(args.count):
            print("=== %s  %s\n%s\n" % (chat["id"], chat["title"], text))
        left = [c for c in active(load())["chats"] if c["state"] in ("asked", "stopped")]
        print("%d more after these." % len(left))
    elif args.command == "mark":
        mark(args.chat, args.state)
    elif args.command == "end":
        print("\n".join(end(args.anyway)))
    elif args.command == "status":
        state = load()
        print("\n".join(report(state["run"])) if state["run"] else "No update is going on.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
