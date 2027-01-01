"""UserPromptSubmit hook: tell a running session that the plugin was updated.

A session loads the plugin's skills and hooks when it starts. When a newer version is
installed while it runs, this hook (still the old copy) sees the newer version in
Claude Code's installed_plugins.json and adds one notice to the session's context,
once per session and version, telling it to re-read the skills from the new folder.

Prints nothing in a project whose AGENTS.md has no "Workflow settings" section, and
nothing when the installed version is not newer.
"""

import json
import os
import re
import sys
import tempfile

from workflow_settings import load_settings

PLUGIN_NAME = "dean-agent-workflow"
PLUGIN_ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

NOTICE = """\
dean-agent-workflow was updated from {old} to {new} while this session was running.
This session still has {old}'s skills and rules loaded. Before going on, re-read the
skills you are using (and any you are about to use) from:
  {skills}
and follow them from now on. The rules shown at session start are in:
  {rules}
If you started sessions for work items, tell each open one to re-read them too.
{hooks}
"""

SAME_HOOKS = "The hooks already follow {new}, so nothing has to be restarted."
NEW_HOOKS = ("{new} also changes which hooks there are. That takes effect once the Claude app is restarted. Tell "
             "the owner once, unless a coordinator started you: update-workflow can pause all chats and resume them.")


def version_tuple(text):
    """Return a comparable tuple for a version such as "0.3.2", or None."""
    parts = re.findall(r"\d+", str(text or ""))
    return tuple(int(p) for p in parts) if parts else None


def own_version(root=PLUGIN_ROOT):
    try:
        with open(os.path.join(root, ".claude-plugin", "plugin.json"), encoding="utf-8") as f:
            return json.load(f).get("version")
    except (OSError, ValueError):
        return None


def installed_record(config_dir=None):
    """Return (version, install path) of the newest installed copy, or (None, None)."""
    config_dir = config_dir or os.environ.get("CLAUDE_CONFIG_DIR") or os.path.join(
        os.path.expanduser("~"), ".claude"
    )
    path = os.path.join(config_dir, "plugins", "installed_plugins.json")
    try:
        with open(path, encoding="utf-8") as f:
            data = json.load(f)
    except (OSError, ValueError):
        return None, None
    plugins = data.get("plugins", data) if isinstance(data, dict) else {}
    best = (None, None)
    for key, entries in plugins.items():
        if not str(key).startswith(PLUGIN_NAME + "@"):
            continue
        for entry in entries if isinstance(entries, list) else [entries]:
            if not isinstance(entry, dict):
                continue
            version = entry.get("version")
            if version_tuple(version) and (
                best[0] is None or version_tuple(version) > version_tuple(best[0])
            ):
                best = (version, entry.get("installPath"))
    return best


def needs_restart(install_path, root=PLUGIN_ROOT):
    """Whether the installed copy has other hooks than the one this chat loaded."""
    def hooks(folder):
        try:
            with open(os.path.join(folder, "hooks", "hooks.json"), encoding="utf-8") as f:
                return json.load(f)
        except (OSError, ValueError):
            return None
    return hooks(install_path) != hooks(root)


def already_told(session_id, version, marker_dir=None):
    """Record that this session heard about version; return True if it already had."""
    if not session_id:
        return False
    marker_dir = marker_dir or os.path.join(tempfile.gettempdir(), PLUGIN_NAME + "-notices")
    name = re.sub(r"[^\w.-]", "_", "%s-%s" % (session_id, version))
    marker = os.path.join(marker_dir, name)
    if os.path.exists(marker):
        return True
    try:
        os.makedirs(marker_dir, exist_ok=True)
        with open(marker, "w", encoding="utf-8") as f:
            f.write("told\n")
    except OSError:
        pass
    return False


def notice_for(event, root=PLUGIN_ROOT, config_dir=None, marker_dir=None):
    """Return the notice text for this event, or "" when there is nothing to say."""
    settings, _repo = load_settings(event.get("cwd"))
    if settings is None:
        return ""
    old = own_version(root)
    new, install_path = installed_record(config_dir)
    if not (version_tuple(old) and version_tuple(new)) or version_tuple(new) <= version_tuple(old):
        return ""
    if not install_path or not os.path.isdir(install_path):
        return ""
    if already_told(event.get("session_id"), new, marker_dir):
        return ""
    return NOTICE.format(
        old=old,
        new=new,
        skills=os.path.join(install_path, "skills"),
        rules=os.path.join(install_path, "hooks", "session_start.py"),
        hooks=(NEW_HOOKS if needs_restart(install_path, root) else SAME_HOOKS).format(new=new),
    )


def main():
    try:
        event = json.loads(sys.stdin.buffer.read().decode("utf-8"))
    except (ValueError, OSError):
        return 0
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    try:
        sys.stdout.write(notice_for(event))
    except Exception as error:  # never block a prompt because of this notice
        sys.stderr.write("dean-agent-workflow: update notice failed: %s\n" % error)
    return 0


if __name__ == "__main__":
    sys.exit(main())
