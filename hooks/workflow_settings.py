"""Find a project's "Workflow settings" section in its AGENTS.md.

The workflow is on only in a repository whose AGENTS.md has a "## Workflow settings"
section. Each setting is a bullet line: "- Name: value".
"""

import os
import re

SECTION_HEADING = "## Workflow settings"
REQUIRED = ("Owner", "Plane project", "Test command")


def find_repository_root(start):
    """Return the nearest folder at or above start that has a .git file or folder."""
    folder = os.path.abspath(start or os.getcwd())
    while True:
        if os.path.exists(os.path.join(folder, ".git")):
            return folder
        parent = os.path.dirname(folder)
        if parent == folder:
            return None
        folder = parent


def parse_settings(text):
    """Return the settings as a dict, or None when the text has no settings section."""
    lines = text.splitlines()
    try:
        start = next(i for i, line in enumerate(lines) if line.strip() == SECTION_HEADING)
    except StopIteration:
        return None
    settings = {}
    for line in lines[start + 1:]:
        if line.startswith("## ") or line.startswith("# "):
            break
        match = re.match(r"^\s*[-*]\s+([^:]+):\s*(.*)$", line)
        if match:
            value = match.group(2).strip()
            if value.startswith("`") and value.endswith("`") and value.count("`") == 2:
                value = value[1:-1]
            settings[match.group(1).strip()] = value
    return settings


def load_settings(start):
    """Return (settings, repository root) for the repository holding start.

    settings is None when the repository does not use the workflow.
    """
    root = find_repository_root(start)
    if root is None:
        return None, None
    path = os.path.join(root, "AGENTS.md")
    try:
        with open(path, encoding="utf-8") as handle:
            text = handle.read()
    except OSError:
        return None, root
    return parse_settings(text), root


def missing_settings(settings):
    return [name for name in REQUIRED if not settings.get(name)]


def plane_key(settings):
    """Return the Plane project identifier in upper case, or "" when it is not set."""
    return settings.get("Plane project", "").strip().upper()
