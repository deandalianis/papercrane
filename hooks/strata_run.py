"""Run the local Strata model as a coding worker for a Claude item session.

    python strata_run.py check
    python strata_run.py run --worktree DIR --brief-file FILE --test-command CMD
                             [--fetch-domain DOMAIN]... [--timeout-minutes 30]
                             [--effort low|medium|high|max]

Both print one JSON object. `run` starts the headless Claude Code CLI against Strata
in DIR, with the brief on stdin and only these tools: Read, Glob, Grep, Edit and Write
inside DIR, Bash for the test command only, and WebFetch for the named domains. Only
one run at a time; a run past its time limit is stopped.

Exit codes: 0 done (or Strata ready), 1 failed or timed out, 2 bad arguments,
3 busy or Strata unavailable.

This is not a sandbox: the test command runs code Strata wrote, with your rights.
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
    """Where the Strata runs keep their own Claude Code settings, history and lock."""
    return os.environ.get("STRATA_CONFIG_DIR") or os.path.join(
        os.path.expanduser("~"), ".claude-strata")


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
        return {"ok": True, "model": model["id"], "context": int(context)}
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


def build_command(cli, test_command, fetch_domains, effort="medium"):
    """The CLI command line for one run; the brief goes in on stdin, not here."""
    if effort not in EFFORTS:
        raise ValueError("unknown effort %r: use %s" % (effort, ", ".join(EFFORTS)))
    tools = ["Read", "Glob", "Grep", "Edit", "Write", "Bash"]
    allowed = ["Read", "Glob", "Grep", "Edit(./**)", "Write(./**)", "Bash(%s)" % test_command]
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


def acquire_lock(path):
    """Take the one-run-at-a-time lock; a lock whose process is gone is taken over."""
    os.makedirs(os.path.dirname(path), exist_ok=True)
    for _attempt in range(2):
        try:
            handle = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY)
        except FileExistsError:
            try:
                with open(path, encoding="utf-8") as existing:
                    owner = int(existing.read().strip() or 0)
            except (OSError, ValueError):
                owner = 0
            if _pid_running(owner):
                return False
            try:
                os.remove(path)
            except FileNotFoundError:
                pass
            continue
        with os.fdopen(handle, "w", encoding="utf-8") as lock:
            lock.write(str(os.getpid()))
        return True
    return False


def release_lock(path):
    try:
        os.remove(path)
    except FileNotFoundError:
        pass


def _changed_paths(worktree):
    """`git status --porcelain` lines for the worktree, untracked files one by one."""
    out = subprocess.run(
        ["git", "-C", worktree, "status", "--porcelain", "--untracked-files=all"],
        capture_output=True, text=True, encoding="utf-8", errors="replace", check=False,
    ).stdout
    return [line for line in out.splitlines() if line.strip()]


def _path_of(line):
    path = line[3:].split(" -> ")[-1].strip()
    return path[1:-1] if path.startswith('"') and path.endswith('"') else path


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


def run(worktree, brief, test_command, fetch_domains, cli, url, config, timeout_s=1800,
        effort="medium"):
    """One Strata run in the worktree; returns the result dict (see the module docstring)."""
    started = time.monotonic()
    strata = check_strata(url)
    if not strata["ok"]:
        return _report("unavailable", strata["reason"], started)
    lock = os.path.join(config, "strata-run.lock")
    if not acquire_lock(lock):
        return _report("busy", "Another Strata run is going.", started)
    try:
        before = set(_changed_paths(worktree))
        options = {"start_new_session": True} if os.name != "nt" else {
            "creationflags": subprocess.CREATE_NEW_PROCESS_GROUP}
        process = subprocess.Popen(
            build_command(cli, test_command, fetch_domains, effort), cwd=worktree,
            env=build_env(os.environ, url, strata["model"], strata["context"], config),
            stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
            text=True, encoding="utf-8", errors="replace", **options,
        )
        timed_out = False
        try:
            output, errors = process.communicate(brief, timeout=timeout_s)
        except subprocess.TimeoutExpired:
            timed_out = True
            _kill_tree(process)
            output, errors = process.communicate()
        changed = sorted({_path_of(line) for line in set(_changed_paths(worktree)) - before})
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
    start.add_argument("--fetch-domain", action="append", default=[])
    start.add_argument("--timeout-minutes", type=float, default=30)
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
                     timeout_s=int(args.timeout_minutes * 60), effort=args.effort)
    print(json.dumps(result))
    return EXIT_CODES[result["status"]]


if __name__ == "__main__":
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    sys.exit(main(sys.argv[1:]))
