"""Run the local Strata model as a coding worker for a Claude item session.

    python strata_run.py check
    python strata_run.py run --worktree DIR --brief-file FILE --test-command CMD
                             [--fetch-domain DOMAIN]... [--timeout-minutes 30]

Both print one JSON object. `run` starts the headless Claude Code CLI against Strata
in DIR, with the brief on stdin and only these tools: Read, Glob, Grep, Edit and Write
inside DIR, Bash for the test command only, and WebFetch for the named domains. Only
one run at a time; a run past its time limit is stopped.

Exit codes: 0 done (or Strata ready), 1 failed or timed out, 2 bad arguments,
3 busy or Strata unavailable.

This is not a sandbox: the test command runs code Strata wrote, with your rights.
"""

import glob
import json
import os
import re
import shutil
import urllib.error
import urllib.request

DEFAULT_BASE_URL = "http://127.0.0.1:47831"
DEFAULT_CONTEXT = 32768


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


def build_command(cli, test_command, fetch_domains):
    """The CLI command line for one run; the brief goes in on stdin, not here."""
    tools = ["Read", "Glob", "Grep", "Edit", "Write", "Bash"]
    allowed = ["Read", "Glob", "Grep", "Edit(./**)", "Write(./**)", "Bash(%s)" % test_command]
    if fetch_domains:
        tools.append("WebFetch")
        allowed += ["WebFetch(domain:%s)" % domain for domain in fetch_domains]
    return list(cli) + [
        "-p",
        "--output-format", "json",
        "--permission-mode", "dontAsk",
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
