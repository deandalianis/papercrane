"""Run the local Strata model as a coding worker for a Claude item session.

    python strata_run.py check
    python strata_run.py run --worktree DIR --brief-file FILE --test-command CMD
                             [--allow-command CMD]... [--fetch-domain DOMAIN]...
                             [--timeout-minutes N] [--effort low|medium|high|max]

Both print one JSON object. `run` starts the headless Claude Code CLI against Strata
in DIR, with the brief on stdin and only these tools: Read, Glob, Grep, Edit and Write
inside DIR; Bash for the test command, each --allow-command (exactly as written, or
any arguments after a command that ends in ":*") and the read-only `git status` and
`git diff`; and WebFetch for the named domains. The brief gets closing notes that
list those commands and the standing worker rules. Only
one run at a time. A run has no time limit unless --timeout-minutes gives one; a run
past that limit is stopped.

Exit codes: 0 done (or Strata ready), 1 failed or timed out, 2 bad arguments,
3 busy or Strata unavailable.

This is not a sandbox: the test command and the allowed commands run code Strata
wrote, with your rights.
"""

import argparse
import glob
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import time
import urllib.error
import urllib.request

DEFAULT_BASE_URL = "http://127.0.0.1:47831"
DEFAULT_CONTEXT = 32768
# The CLI sends these as output_config.effort. Strata maps them for Qwen: low and medium as
# they are, high and max both to its highest thinking level.
EFFORTS = ("low", "medium", "high", "max")


def base_url():
    """Strata's address from STRATA_BASE_URL or the default, without a trailing /v1."""
    url = (os.environ.get("STRATA_BASE_URL") or DEFAULT_BASE_URL).strip().rstrip("/")
    return re.sub(r"/v1$", "", url, flags=re.IGNORECASE)


def config_dir():
    """Where the runs keep their own Claude Code settings, history and lock.

    Not the folder of the manual claude-strata launcher: settings added there by hand
    would widen what the runner lets Strata do.
    """
    return os.environ.get("STRATA_CONFIG_DIR") or os.path.join(
        os.path.expanduser("~"), ".claude-strata-runner")


WIDENING_SETTINGS = ("permissions", "hooks", "enabledPlugins")


def widening_settings(config):
    """Keys in the config folder's settings.json that would widen Strata's tools."""
    try:
        with open(os.path.join(config, "settings.json"), encoding="utf-8-sig") as handle:
            settings = json.load(handle)
    except FileNotFoundError:
        return []
    except (OSError, ValueError):
        return ["(unreadable)"]
    return [key for key in WIDENING_SETTINGS if isinstance(settings, dict) and settings.get(key)]


def check_strata(url, timeout=5):
    """Ask Strata which model is loaded: {"ok", "model", "context"} or {"ok", "reason"}."""
    try:
        with urllib.request.urlopen(url + "/v1/models", timeout=timeout) as response:
            body = json.loads(response.read().decode("utf-8"))
    except (OSError, urllib.error.URLError, ValueError) as error:
        return {"ok": False, "reason": "Strata is not answering at %s (%s)." % (url, error)}
    models = body.get("data") if isinstance(body, dict) else None
    for model in models if isinstance(models, list) else []:
        if not isinstance(model, dict) or not model.get("id"):
            continue
        status = model.get("status")
        if isinstance(status, dict) and status.get("value") not in (None, "loaded"):
            continue
        meta = model.get("meta") if isinstance(model.get("meta"), dict) else {}
        context = model.get("context_length") or meta.get("n_ctx") or DEFAULT_CONTEXT
        try:
            context = int(context)
        except (TypeError, ValueError):
            context = DEFAULT_CONTEXT
        return {"ok": True, "model": model["id"], "context": context}
    return {"ok": False, "reason": "Strata at %s has no model loaded." % url}


def _version_key(path):
    version = os.path.basename(os.path.dirname(os.path.dirname(path)))
    return [int(part) if part.isdigit() else 0 for part in version.split(".")]


def find_cli():
    """The Claude Code CLI: one on PATH, else the newest copy the desktop app downloaded."""
    found = shutil.which("claude")
    if found:
        return found
    local = os.environ.get("LOCALAPPDATA")
    if not local:
        return None
    pattern = os.path.join(local, "Claude-Data", "*", "claude-code", "*", "*", "claude.exe")
    copies = sorted(glob.glob(pattern), key=_version_key)
    return copies[-1] if copies else None


# Read-only commands every run may use, to see what it has changed.
GIT_COMMANDS = ("git status", "git diff")


def run_commands(test_command, commands=()):
    """Every command Strata may run, the test command first, without duplicates."""
    found = []
    for command in (test_command, *commands, *GIT_COMMANDS):
        command = command.strip()
        if command and command not in found:
            found.append(command)
    return found


def build_command(cli, test_command, fetch_domains, effort="medium", commands=()):
    """The CLI command line for one run; the brief goes in on stdin, not here.

    A command ending in ":*" lets Strata add arguments after it; any other runs only
    exactly as written.
    """
    if effort not in EFFORTS:
        raise ValueError("unknown effort %r: use %s" % (effort, ", ".join(EFFORTS)))
    tools = ["Read", "Glob", "Grep", "Edit", "Write", "Bash"]
    allowed = ["Read", "Glob", "Grep", "Edit(./**)", "Write(./**)"]
    allowed += ["Bash(%s)" % command for command in run_commands(test_command, commands)]
    if fetch_domains:
        tools.append("WebFetch")
        allowed += ["WebFetch(domain:%s)" % domain for domain in fetch_domains]
    return list(cli) + [
        "-p",
        "--output-format", "json",
        "--permission-mode", "dontAsk",
        "--effort", effort,
        "--tools", ",".join(tools),
        "--allowedTools", *allowed,
        "--strict-mcp-config",
        "--disable-slash-commands",
        "--setting-sources", "user",
    ]


WORKER_RULES = """## How to work

- Read a file before you change it, and change only what the task needs.
- Make small edits with Edit; use Write only for a new file.
- Do not change the tests unless the task says so.
- Do not commit, and run no git command but `git status` and `git diff`.
- Run the test command after your changes. When the tests pass, stop.
- If you cannot finish, stop and say what blocked you instead of guessing.
- End with a short summary: what you changed, in which files, and the test result.
"""


def brief_with_commands(brief, test_command, commands=()):
    """The brief with closing notes: the commands Strata may run and the worker rules."""
    lines = []
    for command in run_commands(test_command, commands):
        if command.endswith(":*"):
            lines.append("- `%s` followed by any arguments" % command[:-2])
        else:
            lines.append("- `%s`" % command)
    return (brief.rstrip() + "\n\n## Commands you can run\n\nFrom the worktree folder, only "
            "these; any other command is refused:\n\n" + "\n".join(lines) + "\n\n" + WORKER_RULES)


def build_env(environ, url, model, context, config):
    """The environment for the CLI: pointed at Strata, nothing inherited from Claude."""
    env = {
        key: value for key, value in environ.items()
        if not key.upper().startswith(("ANTHROPIC", "CLAUDE")) and key.upper() != "API_TIMEOUT_MS"
    }
    env.update({
        "CLAUDE_CONFIG_DIR": config,
        "ANTHROPIC_BASE_URL": url,
        "ANTHROPIC_AUTH_TOKEN": "strata",
        "ANTHROPIC_MODEL": model,
        "ANTHROPIC_DEFAULT_OPUS_MODEL": model,
        "ANTHROPIC_DEFAULT_SONNET_MODEL": model,
        "ANTHROPIC_DEFAULT_HAIKU_MODEL": model,
        "CLAUDE_CODE_SUBAGENT_MODEL": model,
        "CLAUDE_CODE_MAX_CONTEXT_TOKENS": str(context),
        "CLAUDE_CODE_AUTO_COMPACT_WINDOW": str(context),
        "CLAUDE_CODE_MAX_OUTPUT_TOKENS": "16000",
        "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
        "CLAUDE_CODE_ATTRIBUTION_HEADER": "0",
        "API_TIMEOUT_MS": "1800000",
    })
    return env


def _pid_running(pid):
    if pid <= 0:
        return False
    if os.name == "nt":
        import ctypes
        kernel = ctypes.windll.kernel32
        handle = kernel.OpenProcess(0x1000, False, pid)  # PROCESS_QUERY_LIMITED_INFORMATION
        if not handle:
            return False
        code = ctypes.c_ulong()
        try:
            return bool(kernel.GetExitCodeProcess(handle, ctypes.byref(code))) and code.value == 259
        finally:
            kernel.CloseHandle(handle)
    try:
        os.kill(pid, 0)
    except ProcessLookupError:
        return False
    except PermissionError:
        return True
    return True


def _read_lock(path):
    """(pid, taken at) from a lock file; (0, 0) when it cannot be read."""
    try:
        with open(path, encoding="utf-8") as existing:
            parts = existing.read().split()
        return int(parts[0]), float(parts[1]) if len(parts) > 1 else 0.0
    except (OSError, ValueError, IndexError):
        return 0, 0.0


def acquire_lock(path, max_age_s=2400):
    """Take the one-run-at-a-time lock.

    The lock holds "<pid> <time taken>". It is taken over when its process is gone, or
    when it is older than max_age_s (Windows reuses process ids). A lock file just
    being written, still empty, counts as held.
    """
    os.makedirs(os.path.dirname(path), exist_ok=True)
    for _attempt in range(2):
        try:
            handle = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY)
        except FileExistsError:
            owner, taken = _read_lock(path)
            if owner == 0:
                try:
                    if time.time() - os.path.getmtime(path) < 5:
                        return False
                except OSError:
                    continue
            elif _pid_running(owner) and time.time() - taken < max_age_s:
                return False
            try:
                os.remove(path)
            except FileNotFoundError:
                pass
            continue
        with os.fdopen(handle, "w", encoding="utf-8") as lock:
            lock.write("%d %d" % (os.getpid(), time.time()))
        # Two runs taking over the same stale lock: only the one whose id is in it goes on.
        return _read_lock(path)[0] == os.getpid()
    return False


def release_lock(path):
    try:
        os.remove(path)
    except FileNotFoundError:
        pass


def _snapshot(worktree):
    """Size and modification time of every file in the worktree but .git, by path.

    Unlike git status, this also sees files git ignores and files already changed
    before the run.
    """
    files = {}
    for folder, dirs, names in os.walk(worktree):
        dirs[:] = [name for name in dirs if name != ".git"]
        for name in names:
            path = os.path.join(folder, name)
            try:
                info = os.stat(path)
            except OSError:
                continue
            relative = os.path.relpath(path, worktree).replace(os.sep, "/")
            files[relative] = (info.st_size, info.st_mtime_ns)
    return files


def _changed(before, after):
    return sorted(path for path in set(before) | set(after) if before.get(path) != after.get(path))


def _kill_tree(process):
    if os.name == "nt":
        subprocess.run(["taskkill", "/T", "/F", "/PID", str(process.pid)],
                       capture_output=True, check=False)
    else:
        try:
            os.killpg(process.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass


def _parse_result(output):
    for line in reversed(output.splitlines()):
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            data = json.loads(line)
        except ValueError:
            continue
        if isinstance(data, dict) and data.get("type") == "result":
            return data
    return None


def _report(status, summary, started, changed=(), turns=0, denied=()):
    return {
        "status": status, "summary": summary, "changed_files": list(changed),
        "seconds": int(time.monotonic() - started), "turns": turns, "denied_tools": list(denied),
    }


def run(worktree, brief, test_command, fetch_domains, cli, url, config, timeout_s=None,
        effort="medium", commands=()):
    """One Strata run in the worktree; returns the result dict (see the module docstring).

    timeout_s None means no time limit: the run goes on until the CLI finishes.
    """
    started = time.monotonic()
    strata = check_strata(url)
    if not strata["ok"]:
        return _report("unavailable", strata["reason"], started)
    if not os.path.isdir(worktree):
        return _report("failed", "The worktree %s does not exist." % worktree, started)
    widening = widening_settings(config)
    if widening:
        return _report("unavailable", "%s sets %s, which would widen Strata's tools; remove "
                       "them first." % (os.path.join(config, "settings.json"),
                                        ", ".join(widening)), started)
    lock = os.path.join(config, "strata-run.lock")
    # Without a limit, a lock whose process still runs counts as held for up to a day.
    max_age_s = timeout_s + 600 if timeout_s else 86400
    if not acquire_lock(lock, max_age_s=max_age_s):
        return _report("busy", "Another Strata run is going (lock: %s)." % lock, started)
    try:
        before = _snapshot(worktree)
        options = {"start_new_session": True} if os.name != "nt" else {
            "creationflags": subprocess.CREATE_NEW_PROCESS_GROUP}
        try:
            process = subprocess.Popen(
                build_command(cli, test_command, fetch_domains, effort, commands), cwd=worktree,
                env=build_env(os.environ, url, strata["model"], strata["context"], config),
                stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                text=True, encoding="utf-8", errors="replace", **options,
            )
        except OSError as error:
            return _report("failed", "Could not start the CLI: %s" % error, started)
        timed_out = False
        try:
            output, errors = process.communicate(
                brief_with_commands(brief, test_command, commands), timeout=timeout_s)
        except subprocess.TimeoutExpired:
            timed_out = True
            _kill_tree(process)
            output, errors = process.communicate()
        changed = _changed(before, _snapshot(worktree))
        if timed_out:
            return _report("timeout", "Stopped after %d seconds." % timeout_s, started, changed)
        data = _parse_result(output or "")
        if data is None:
            tail = ((output or "") + (errors or "")).strip()[-2000:]
            return _report("failed", "No result from the CLI: " + tail, started, changed)
        denied = [d.get("tool_name", "?") for d in data.get("permission_denials") or []
                  if isinstance(d, dict)]
        status = "failed" if data.get("is_error") or process.returncode else "done"
        return _report(status, str(data.get("result", "")), started, changed,
                       int(data.get("num_turns") or 0), denied)
    finally:
        release_lock(lock)


EXIT_CODES = {"done": 0, "failed": 1, "timeout": 1, "busy": 3, "unavailable": 3}


def main(argv):
    parser = argparse.ArgumentParser(prog="strata_run.py")
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("check")
    start = commands.add_parser("run")
    start.add_argument("--worktree", required=True)
    start.add_argument("--brief-file", required=True)
    start.add_argument("--test-command", required=True)
    start.add_argument("--allow-command", action="append", default=[])
    start.add_argument("--fetch-domain", action="append", default=[])
    start.add_argument("--timeout-minutes", type=float, default=None)
    start.add_argument("--effort", choices=EFFORTS, default="medium")
    try:
        args = parser.parse_args(argv)
    except SystemExit:
        return 2
    if args.command == "check":
        result = check_strata(base_url())
        print(json.dumps(result))
        return 0 if result["ok"] else 3
    try:
        with open(args.brief_file, encoding="utf-8-sig") as handle:
            brief = handle.read()
    except OSError as error:
        print(json.dumps({"status": "failed", "summary": "Cannot read the brief: %s" % error}))
        return 2
    cli = find_cli()
    if cli is None:
        result = _report("unavailable", "The Claude Code CLI was not found.", time.monotonic())
    else:
        result = run(os.path.abspath(args.worktree), brief, args.test_command, args.fetch_domain,
                     [cli] if isinstance(cli, str) else cli, base_url(), config_dir(),
                     timeout_s=int(args.timeout_minutes * 60) if args.timeout_minutes else None,
                     effort=args.effort, commands=args.allow_command)
    print(json.dumps(result))
    return EXIT_CODES[result["status"]]


if __name__ == "__main__":
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    sys.exit(main(sys.argv[1:]))
