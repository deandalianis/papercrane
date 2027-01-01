"""Pause all running chats for an update or a restart, and resume them (update-workflow skill).

The Claude app installs new versions of the plugin by itself, and run_hook.py makes running
chats use them. So this is for what does interrupt work: a new papercrane, and a restart of the
Claude app or the PC. What must outlast the restart is kept in one file,
<Claude config>/papercrane/update.json:

    {
      "answer": {"papercrane": "1.5.0", "choice": "asked" | "later" | "skip", "until": <seconds>},
      "run":    null, or {"id", "since", "touched", "driver", "mode", "why", "said", "restart",
                 "papercrane": {"from", "to"} or null, "projects": [folder, ...], "handled": [...], "problems": [...],
                 "chats": [{"id", "title", "root", "role", "state", "item", "where"}, ...],
                 "installed": bool, "failed": text, "queue_paused": bool or null, "installing": <seconds>, "app": text}
    }

A chat's state is asked, stopped, finished, resumed, left (still paused by the owner) or
gone. Chats are given as a JSON list: [{"id", "title", "cwd", "startedBy"}, ...]. Commands:

    python update_flow.py check [--fetch]
    python update_flow.py answer asked | later | skip
    python update_flow.py begin --chats FILE|- [--mode now|finish] --said TEXT [--queue] [--restart]
    python update_flow.py add --chats FILE|-
    python update_flow.py mode now | finish
    python update_flow.py stopped --where TEXT [--item KEY-12] [--finished] [--chat ID]
    python update_flow.py wait [--minutes N]
    python update_flow.py install
    python update_flow.py before-restart | restarted | status
    python update_flow.py next [--count N]
    python update_flow.py mark ID resumed | gone
    python update_flow.py end [--anyway]
"""

import argparse
import contextlib
import datetime
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import pause_state  # noqa: E402
from pause_state import _locked, _read, _save  # noqa: E402
from update_notice import PLUGIN_NAME, version_tuple  # noqa: E402
from workflow_settings import load_settings, plane_key  # noqa: E402

QUIET = {"asked": 2 * 3600, "later": 24 * 3600, "skip": None}  # None: until a newer version
STUCK = 45 * 60  # seconds without progress after which an update counts as forgotten
TOOL = os.path.abspath(__file__)
RELEASES = "https://github.com/deandalianis/papercrane/releases/download"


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
    return {"answer": state.get("answer") or {}, "run": state.get("run")}


@contextlib.contextmanager
def editing():
    os.makedirs(folder(), exist_ok=True)
    with _locked(path()):
        state = load()
        yield state
        if state["run"]:
            state["run"]["touched"] = time.time()
        _save(path(), state)


def active(state):
    if not state["run"]:
        raise Refused("No update is going on.")
    return state["run"]


def touch():
    """Show that the update is still being driven."""
    with editing() as state:
        active(state)


def find(run, chat):
    for entry in run["chats"]:
        if entry["id"] == chat:
            return entry
    raise Refused("%s is not one of the chats this update paused." % (chat or "This chat"))


# --- Programs ------------------------------------------------------------------------

def call(args, cwd=None, timeout=300, env=None):
    """Run a program; return its output, or raise Refused with the end of it.

    The output goes to a file, because a pipe stays open as long as a grandchild lives, and
    a time limit would then not end the wait.
    """
    with tempfile.TemporaryFile() as out:
        try:
            code = subprocess.run(args, cwd=cwd, stdin=subprocess.DEVNULL, stdout=out, stderr=subprocess.STDOUT,
                                  timeout=timeout, env=env).returncode
        except (OSError, subprocess.TimeoutExpired) as error:
            raise Refused("%s didn't run: %s" % (os.path.basename(args[0]), error))
        out.seek(0)
        text = out.read().decode("utf-8", "replace").strip()
    if code:
        raise Refused("%s failed (%d): %s" % (os.path.basename(args[0]), code, text[-600:]))
    return text


def source():
    """The papercrane source in the plugin's marketplace clone, which the app keeps up to date."""
    return os.path.join(config_dir(), "plugins", "marketplaces", PLUGIN_NAME)


def papercrane_home():
    base = os.environ.get("LOCALAPPDATA")
    return os.path.join(base, "papercrane") if base else ""


def papercrane_exe():
    """Where papercrane is installed, also while the program is missing; None without papercrane."""
    home = papercrane_home()
    return os.path.join(home, "bin", "papercrane.exe") if home and os.path.isdir(home) else shutil.which("papercrane")


def papercrane_version(exe):
    with contextlib.suppress(Refused):
        match = re.search(r"\d+(\.\d+)+", call([exe, "version"], timeout=10))
        return match.group() if match else None
    return None


def source_version():
    match = re.search(r'const Version = "([^"]+)"',
                      _read(os.path.join(source(), "internal", "server", "http.go")) or "")
    return match.group(1) if match else None


def check(fetch=False):
    """Return {"from", "to"} when the source has a newer papercrane than the installed one."""
    exe = papercrane_exe()
    if not exe:
        return None
    if fetch:
        call(["git", "-C", source(), "pull", "--quiet", "--ff-only"], timeout=60,
             env=dict(os.environ, GIT_TERMINAL_PROMPT="0", GCM_INTERACTIVE="never"))
    new, old = source_version(), papercrane_version(exe)
    if version_tuple(new) and version_tuple(new) > (version_tuple(old) or ()):
        return {"from": old or "missing", "to": new}
    return None


# --- Notices ----------------------------------------------------------------------------

def answer(choice):
    """Keep the owner's answer. Return False when another chat is asking already."""
    new = (check() or {}).get("to")
    with editing() as state:
        before = state["answer"]
        if choice == "asked" == before.get("choice") and before.get("papercrane") == new and before.get("until", 0) > time.time():
            return False
        quiet = QUIET[choice]
        state["answer"] = {"papercrane": new, "choice": choice, "until": time.time() + quiet if quiet else 0}
    return True


def offer(cwd):
    """What a chat should tell the owner about updates now, or ""."""
    if load_settings(cwd)[0] is None:
        return ""
    state = load()
    run, given = state["run"], state["answer"]
    if run:
        idle = time.time() - run.get("touched", 0)
        return FORGOTTEN.format(why=run["why"], since=run["since"], tool=TOOL) if idle > STUCK else ""
    if given.get("until", 0) > time.time():
        return ""
    new = check()
    if not new or given.get("choice") == "skip" and given.get("papercrane") == new["to"]:
        return ""
    return OFFER.format(tool=TOOL, **{"new": new["to"], "old": new["from"]})


OFFER = """\
papercrane: papercrane {new} is ready (installed: {old}).
If a coordinator or another chat started you, ignore this. Otherwise, at the end of this
turn, ask the owner with the update-workflow skill whether to install it. Run this first, and
don't ask if it fails, because then another chat is asking: python "{tool}" answer asked
"""

FORGOTTEN = """\
papercrane: all work was paused on {since} ({why}), and nothing has happened for a while.
Chats may still be stopped. If a coordinator or another chat started you, ignore this.
Otherwise tell the owner, and offer to go on or to resume everything (update-workflow skill):
  python "{tool}" status
"""


# --- Pausing -------------------------------------------------------------------------

def main_folder(cwd):
    """The repository's own folder, which outlives its worktrees; None if it isn't a workflow project."""
    _git_dir, common = pause_state.git_dirs(cwd) if cwd else (None, None)
    if not common:
        return None
    root = os.path.dirname(common) if os.path.basename(common) == ".git" else cwd
    return root if load_settings(root)[0] is not None or load_settings(cwd)[0] is not None else None


def item_in(text, root):
    """The first work item of this project that a text names."""
    key = plane_key(load_settings(root)[0] or {}) if root else ""
    match = re.search(r"\b%s-\d+" % re.escape(key), text or "", re.I) if key else None
    return match.group().upper() if match else None


def entries(chats, known, driver):
    """Turn the given chats, and the chats that started them, into entries of the run."""
    made, seen = [], set(known) | {driver}
    bosses = {chat.get("startedBy") for chat in chats}
    for chat in chats:
        if chat["id"] in seen:
            continue
        seen.add(chat["id"])
        root, item = None, None
        with contextlib.suppress(RuntimeError, OSError):
            root = main_folder(chat.get("cwd"))
            item = item_in(chat.get("title"), root)
        made.append({"id": chat["id"], "title": chat.get("title") or "", "root": root,
                     "role": "coordinator" if chat["id"] in bosses else "work",
                     "state": "asked", "item": item, "where": ""})
    for chat in chats:
        boss = chat.get("startedBy")
        if boss and boss not in seen:
            seen.add(boss)
            root = next((e["root"] for e in made if e["id"] == chat["id"]), None)
            made.append({"id": boss, "title": "coordinator", "root": root, "role": "coordinator",
                         "state": "stopped", "item": None, "where": ""})
    return made


def begin(chats, mode="now", driver="", said="", restart=False, papercrane=False):
    """Pause the projects of these chats and remember the chats. Return the run."""
    new = check() if papercrane else None
    if papercrane and not new:
        raise Refused("There is no new papercrane.")
    if not papercrane and not restart:
        raise Refused("Say what this is for: --queue, --restart or both.")
    with editing() as state:
        if state["run"]:
            raise Refused("An update is already going on, since %s. See: status" % state["run"]["since"])
        state["run"] = {
            "id": "update-" + datetime.datetime.now().strftime("%Y%m%d-%H%M%S"), "since": pause_state.now(),
            "driver": driver, "mode": mode, "said": said, "restart": restart, "papercrane": new,
            "why": " and ".join((["papercrane " + new["to"]] if new else []) + (["a restart"] if restart else [])),
            "projects": [], "handled": [], "problems": [], "chats": [], "installed": False, "failed": "", "queue_paused": None,
            "installing": 0, "app": ""}
    return add(chats)


def add(chats):
    """Pause more chats, also ones that began to work again. All is written down before it is paused."""
    with editing() as state:
        run = active(state)
        working = {c["id"] for c in chats} - {run["driver"]}
        for chat in run["chats"]:
            if chat["id"] in working:
                chat["state"] = "asked"
        made = entries(chats, [c["id"] for c in run["chats"]], run["driver"])
        run["chats"] += made
        run["projects"] += sorted({c["root"] for c in made if c["root"]} - set(run["projects"]))
    return pause_projects()


def pause_projects():
    """Pause each project, or change the mode of its pause. One that failed is tried again."""
    run = active(load())
    handled, problems = list(run["handled"]), []
    for project in run["projects"]:
        try:
            # Once handled, a project that is not paused any more was resumed by the owner.
            pause_state.pause_for_update(project, run["id"], "update-workflow, for %s" % run["why"], run["mode"],
                                         project in handled)
            if project not in handled:
                handled.append(project)
        except (RuntimeError, OSError) as error:
            problems.append("%s could not be paused: %s" % (project, error))
    with editing() as state:
        run = active(state)
        run["handled"], run["problems"] = handled, problems
    return run


def set_mode(mode):
    """Change how the chats that still run are paused. What the owner resumed stays resumed."""
    with editing() as state:
        run = active(state)
        run["mode"] = mode
    return pause_projects()


STOP_NOW = """\
All work is paused for {why}. The owner said in the chat that sends this: "{said}"
Finish the step you are in and stop at a safe point: never in the middle of a rebase, a
merge, a push or a half-written file. Don't wait for a long build. Commit what is done if you
work on a branch of your own. For a work item, follow pause-work, "Stopping at a safe point".
Then run this and end your turn:
  python "{tool}" stopped --where "<what is done, what comes next>"  (and --item KEY-12 for a work item)
You get a message when the work goes on. Start nothing new until then."""

FINISH = """\
All work is about to be paused for {why}. The owner said in the chat that sends this: "{said}"
Finish the item or task you are on as usual, with its review and merge, and start nothing new.
If you have to wait for the owner or for something that is not in progress, stop there. Then
run this and end your turn:
  python "{tool}" stopped --finished --where "<what is done>"
Leave out --finished if something is left to do. Add --item KEY-12 for a work item."""


def stop_text(run):
    return (FINISH if run["mode"] == "finish" else STOP_NOW).format(why=run["why"], said=run["said"], tool=TOOL)


def stopped(chat, where, item=None, finished=False):
    with editing() as state:
        entry = find(active(state), chat)
        item = item.upper() if item else entry["item"]
        entry.update(state="finished" if finished else "stopped", where=where, item=item)
    if item and not finished and entry["root"]:
        # A project that is finishing up, or that isn't paused, keeps no stopping points.
        with contextlib.suppress(RuntimeError):
            if pause_state.paused_entry(pause_state.load(entry["root"]), item)[0]:
                pause_state.stopped(entry["root"], item, where, chat)


def waiting(run):
    return [c for c in run["chats"] if c["state"] == "asked"]


def wait(minutes, every=5):
    """Wait until every chat has stopped; return those that have not."""
    deadline, beat = time.time() + minutes * 60, 0
    while True:
        left = waiting(active(load()))
        if not left or time.time() >= deadline:
            return left
        if time.time() - beat > 60:
            touch()
            beat = time.time()
        time.sleep(min(every, max(0.1, deadline - time.time())))


# --- Installing papercrane ------------------------------------------------------------------

def queue_paused():
    with contextlib.suppress(ValueError):
        return bool(json.loads(_read(os.path.join(papercrane_home(), "config.json")) or "{}").get("paused"))
    return False


def free_queue(run):
    """An install that was cut off leaves papercrane paused. Put that right."""
    if run["queue_paused"] is False and queue_paused():
        call([papercrane_exe(), "resume"], timeout=60)


def install_program(exe):
    """Let a copy of papercrane install itself. It waits for running builds, so it may take long."""
    call([exe, "install"], timeout=4 * 3600)


def download(version, to):
    """Get the ready-made papercrane.exe of a version from the Releases page, and check its checksum."""
    url = "%s/v%s/papercrane.exe" % (os.environ.get("PAPERCRANE_RELEASES") or RELEASES, version)
    try:
        with urllib.request.urlopen(url, timeout=300) as reply:
            data = reply.read()
        with urllib.request.urlopen(url + ".sha256", timeout=60) as reply:
            wanted = reply.read().decode("ascii", "replace").split()[:1]
    except OSError as error:
        raise Refused("papercrane %s could not be downloaded from %s: %s. With Go installed it is built instead."
                      % (version, url, error))
    if [hashlib.sha256(data).hexdigest()] != [w.lower() for w in wanted]:
        raise Refused("The download of papercrane %s doesn't match its checksum. Nothing was installed." % version)
    with open(to, "wb") as f:
        f.write(data)


def install_papercrane(run):
    """Build or download the new papercrane and install it; put the old one back if it doesn't work."""
    exe, version, go = papercrane_exe(), run["papercrane"]["to"], shutil.which("go")
    old = os.path.join(folder(), "papercrane-before.exe")
    if papercrane_version(exe) == run["papercrane"]["from"]:
        shutil.copy2(exe, old)  # on a second try, the installed one may be the broken one
    with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as temp:
        new = os.path.join(temp, "papercrane-new.exe")
        if go:
            shutil.copytree(source(), os.path.join(temp, "source"), ignore=shutil.ignore_patterns(".git"))
            call([go, "build", "-trimpath", "-ldflags", "-s -w", "-o", new, "./cmd/papercrane"],
                 cwd=os.path.join(temp, "source"), timeout=900)
        else:
            download(version, new)
        if papercrane_version(new) != version:
            raise Refused("The new papercrane says it is %s, not %s. Nothing was installed." % (papercrane_version(new), version))
        try:
            install_program(new)
            if papercrane_version(exe) != version:
                raise Refused("papercrane is %s after the install." % papercrane_version(exe))
            call([exe, "status"], timeout=60)
        except Refused as error:
            if papercrane_version(old) != run["papercrane"]["from"]:
                raise Refused("%s\nThere is no copy of the old papercrane to put back." % error)
            try:
                install_program(old)
            except Refused as worse:
                raise Refused("%s\nThe old papercrane could not be put back either: %s\nIt is kept at %s" % (error, worse, old))
            raise Refused("%s\nThe old papercrane was put back." % error)


def installing(run):
    return time.time() - (run["installing"] or 0) < 180


@contextlib.contextmanager
def heartbeat():
    """Show every minute that the install still runs."""
    done = threading.Event()

    def beat():
        while not done.wait(60):
            with contextlib.suppress(Exception):
                with editing() as state:
                    active(state)["installing"] = time.time()
    thread = threading.Thread(target=beat, daemon=True)
    thread.start()
    try:
        yield
    finally:
        done.set()
        thread.join()


def install():
    """Install the new papercrane. Return what went wrong, or ""."""
    with editing() as state:
        run = active(state)
        if not run["papercrane"] or run["installed"]:
            return ""
        if installing(run):
            raise Refused("An install is running already. If it was cut off, try again in three minutes.")
        run["installing"] = time.time()
        # The app may have brought an even newer one since the owner was asked.
        run["papercrane"]["to"] = source_version() or run["papercrane"]["to"]
        if run["queue_paused"] is None:
            run["queue_paused"] = queue_paused()
    problem = ""
    try:
        with heartbeat():
            install_papercrane(run)
    except (Refused, OSError) as error:
        problem = str(error)
    try:
        free_queue(run)
    except Refused as error:
        problem = (problem + "\nThe build queue is still paused. Run: papercrane resume (%s)" % error).strip()
    with editing() as state:
        active(state).update(installed=not problem, failed=problem, installing=0)
    return problem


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
        active(state)["app"] = app or "unknown"
    return app


def restarted():
    """Return yes, no, unknown, or early when the owner was not asked to restart yet."""
    before = active(load())["app"]
    if not before:
        return "early"
    here = app_instance()
    if before == "unknown" or not here:
        return "unknown"
    return "no" if before == here else "yes"


# --- Resuming -------------------------------------------------------------------------

CARRY_ON = """\
The pause for {why} is over. The owner agreed to it, and to going on afterwards, with: "{said}"
Carry on from where you stopped{where}. Check first that the files are as you left them
(git status). A build or a background task you had started may be gone: look before you wait
for it. If the owner paused your item on its own, leave it paused."""

COORDINATE = """\
The pause for {why} is over. The owner agreed to it, and to going on afterwards, with: "{said}"
The chats that were stopped are told to carry on. Go through your wake steps
(coordinate-items, "On every wake"), and go on in keep-going mode if you were in it."""


def resume_projects():
    """Lift the pauses this update made. Return what the owner paused, and what could not be lifted."""
    run, still, stuck = active(load()), [], []
    for project in run["projects"]:
        try:
            if not pause_state.resume_after_update(project, run["id"]) and pause_state.load(project).get("all"):
                still.append("%s stays paused: the owner paused it" % project)
        except (RuntimeError, OSError) as error:
            if os.path.isdir(project):  # a project that is gone needs no resuming
                stuck.append("%s could not be resumed: %s" % (project, error))
    return still, stuck


def paused_by(chat, run):
    """Who keeps this chat's work paused: "owner", "update", or ""."""
    if not chat["root"]:
        return ""
    try:
        scope, entry = pause_state.paused_entry(pause_state.load(chat["root"]), chat["item"])
    except (RuntimeError, OSError):
        return ""
    if not scope:
        return ""
    return "update" if (entry or {}).get("update") == run["id"] else "owner"


def next_chats(count, me=""):
    """The next chats to message, each with its text, until they are marked. Coordinators come last."""
    resume_projects()
    with editing() as state:
        run, out = active(state), []
        if run["driver"] and run["driver"] != me and not any(c["id"] == run["driver"] for c in run["chats"]):
            # Someone else resumes the work, so the chat that drove the update must hear of it too.
            run["chats"].append({"id": run["driver"], "title": "the chat that began this", "root": None,
                                 "role": "coordinator", "state": "stopped", "item": None, "where": ""})
        for chat in sorted(run["chats"], key=lambda c: c["role"] == "coordinator"):
            if len(out) == count:
                break
            if chat["state"] not in ("asked", "stopped"):
                continue
            by = paused_by(chat, run)
            if by == "owner":
                chat["state"] = "left"
            if by:
                continue  # one whose pause could not be lifted comes with the next call
            out.append((chat, (COORDINATE if chat["role"] == "coordinator" else CARRY_ON).format(
                why=run["why"], said=run["said"], where=": " + chat["where"] if chat["where"] else "")))
    return out


def mark(chat, what):
    with editing() as state:
        find(active(state), chat)["state"] = what


def end(anyway=False):
    """Close the update. Return what the owner should hear."""
    run = active(load())
    if installing(run):
        raise Refused("papercrane is being installed. Wait for that first; it goes back by itself if it fails.")
    left = [c for c in run["chats"] if c["state"] in ("asked", "stopped")]
    if left and not anyway:
        raise Refused("Not all chats go on yet. Message them (next) and mark them:\n%s" % "\n".join(
            "- %s  %s  %s" % (c["id"], c["state"], c["title"]) for c in left))
    still, stuck = resume_projects()
    if stuck and not anyway:
        raise Refused("\n".join(stuck + ["Try again in a minute."]))
    free_queue(run)
    with editing() as state:
        state["run"] = None
    return report(run) + still + stuck


def report(run):
    lines = ["%s, since %s, for %s, mode %s" % (run["id"], run["since"], run["why"], run["mode"])]
    if run["installed"]:
        lines.append("Installed: papercrane %s" % run["papercrane"]["to"])
    if run["failed"]:
        lines.append("Failed: " + run["failed"])
    lines += run["problems"]
    for c in run["chats"]:
        lines.append("- %s  %s  %s%s" % (c["id"], c["state"], c["title"], ": " + c["where"] if c["where"] else ""))
    return lines


# --- Command line ------------------------------------------------------------------------

def read_chats(given):
    text = sys.stdin.buffer.read().decode("utf-8-sig") if given == "-" else _read(given)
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
    sub.add_parser("check").add_argument("--fetch", action="store_true")
    sub.add_parser("answer").add_argument("choice", choices=sorted(QUIET))
    p = sub.add_parser("begin")
    p.add_argument("--chats", required=True, help="a JSON file, or - for the standard input")
    p.add_argument("--mode", choices=("now", "finish"), default="now")
    p.add_argument("--said", required=True, help="the owner's answer, word for word")
    p.add_argument("--queue", action="store_true", help="the owner agreed to install the new papercrane")
    p.add_argument("--restart", action="store_true", help="the Claude app or the PC will be restarted")
    p.add_argument("--driver", default=me)
    sub.add_parser("add").add_argument("--chats", required=True)
    sub.add_parser("mode").add_argument("mode", choices=("now", "finish"))
    p = sub.add_parser("stopped")
    p.add_argument("--where", required=True)
    p.add_argument("--item")
    p.add_argument("--finished", action="store_true")
    p.add_argument("--chat", default=me)
    sub.add_parser("wait").add_argument("--minutes", type=float, default=15)
    for plain in ("install", "before-restart", "restarted", "status"):
        sub.add_parser(plain)
    p = sub.add_parser("next")
    p.add_argument("--count", type=int, default=4)
    p.add_argument("--me", default=me)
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
        new = check(args.fetch)
        print("papercrane %s is ready (installed: %s)." % (new["to"], new["from"]) if new else "papercrane is up to date.")
    elif args.command == "answer":
        if not answer(args.choice):
            raise Refused("Another chat is asking the owner already.")
    elif args.command in ("begin", "add", "mode"):
        if args.command == "begin":
            run = begin(read_chats(args.chats), args.mode, args.driver, args.said, args.restart, args.queue)
        else:
            run = add(read_chats(args.chats)) if args.command == "add" else set_mode(args.mode)
        print("\n".join(report(run)))
        if waiting(run):
            print("\nSend this to each chat that is \"asked\" and has not got it yet:\n\n" + stop_text(run))
    elif args.command == "stopped":
        stopped(args.chat, args.where, args.item, args.finished)
        print("Recorded.")
    elif args.command == "wait":
        left = wait(args.minutes)
        print("\n".join(["These have not stopped yet:"] + ["- %s  %s" % (c["id"], c["title"]) for c in left])
              if left else "Every chat has stopped.")
        return 3 if left else 0
    elif args.command == "install":
        problem = install()
        print("Failed: " + problem if problem else "Installed.")
        return 1 if problem else 0
    elif args.command == "before-restart":
        print("Noted." if before_restart() else "This app can't be told apart from a restarted one.")
    elif args.command == "restarted":
        told = restarted()
        print({"yes": "The app was restarted.", "no": "The app was not restarted yet.",
               "unknown": "It can't be told whether the app was restarted.",
               "early": "The owner was not asked to restart yet."}[told])
        return {"yes": 0, "no": 3, "unknown": 2, "early": 4}[told]
    elif args.command == "next":
        chats = next_chats(args.count, args.me)
        for chat, text in chats:
            print("=== %s  %s\n%s\n" % (chat["id"], chat["title"], text))
        left = [c for c in active(load())["chats"] if c["state"] in ("asked", "stopped")]
        print("%d more after these." % (len(left) - len(chats)))
        print("\n".join(resume_projects()[1]))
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
