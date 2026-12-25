"""Find a project's "Workflow settings" section in its AGENTS.md.

The workflow is on only in a repository whose AGENTS.md has a "## Workflow settings"
section. Each setting is a bullet line: "- Name: value". The file is read as UTF-8
(a byte-order mark is ignored, and bytes that are not UTF-8 are replaced, never fatal).
"""

import fnmatch
import os
import re
import time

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


_HEADING = re.compile(r"^\s{0,3}#{1,6}(\s|$)")


def _is_section_heading(line):
    return re.fullmatch(r"##\s+workflow\s+settings\s*#*", line.strip(), re.IGNORECASE) is not None


def parse_settings(text):
    """Return the settings as a dict, or None when the text has no settings section.

    Bold or italic markup around names and values is ignored ("- **Owner:** Dean").
    Any markdown heading ends the section.
    """
    lines = text.splitlines()
    try:
        start = next(i for i, line in enumerate(lines) if _is_section_heading(line))
    except StopIteration:
        return None
    settings = {}
    for line in lines[start + 1:]:
        if _HEADING.match(line):
            break
        match = re.match(r"^\s*[-*+]\s+(.+?):\s*(.*)$", line)
        if not match:
            continue
        raw_name, value = match.group(1).strip(), match.group(2).strip()
        lead = re.match(r"[*_]*", raw_name).group()
        name = raw_name.strip("*_ ")
        if lead and value.startswith(lead):
            value = value[len(lead):].strip()
        marks = re.match(r"[*_]+", value)
        if marks and len(value) > 2 * marks.end() and value.endswith(marks.group()):
            value = value[marks.end():-marks.end()].strip()
        if value.startswith("`") and value.endswith("`") and value.count("`") == 2:
            value = value[1:-1]
        if name:
            settings[name] = value
    return settings


PATIENCE = 3.0  # seconds to wait for a file that another program holds


def patiently(action):
    """Do something with a file, waiting while a virus scanner or a backup holds it.

    Raises FileNotFoundError or NotADirectoryError at once, and RuntimeError when the file
    stays in use: that is not the same as a file that isn't there.
    """
    deadline = time.time() + PATIENCE
    while True:
        try:
            return action()
        except (FileNotFoundError, NotADirectoryError):
            raise
        except OSError as error:
            if time.time() > deadline:
                raise RuntimeError("A file is in use, so this can't be done now: %s. Try again." % error)
            time.sleep(0.05)


def read_text(path):
    """Return a file's text, or None if there is no such file."""
    def read():
        with open(path, encoding="utf-8-sig", errors="replace") as handle:
            return handle.read()
    try:
        return patiently(read)
    except (FileNotFoundError, NotADirectoryError):
        return None


def load_settings(start):
    """Return (settings, repository root) for the repository holding start.

    settings is None when the repository does not use the workflow. Raises RuntimeError
    when AGENTS.md is there but can't be read.
    """
    root = find_repository_root(start)
    if root is None:
        return None, None
    text = read_text(os.path.join(root, "AGENTS.md"))
    return (None if text is None else parse_settings(text)), root


def missing_settings(settings):
    return [name for name in REQUIRED if not settings.get(name)]


STRATA_MODES = ("off", "smart", "strata-first")
STRATA_SETTING = "Strata delegation"
STRATA_COMMANDS_SETTING = "Strata commands"


def strata_mode(settings):
    """Return the "Strata delegation" setting: off, smart or strata-first.

    Only the first word counts; a missing or unknown value means off.
    """
    match = re.match(r"\s*([A-Za-z-]+)", settings.get(STRATA_SETTING, ""))
    word = match.group(1).lower() if match else ""
    return word if word in STRATA_MODES else "off"


def strata_commands(settings):
    """The commands the "Strata commands" setting lists, each in backticks.

    A single command has lost its backticks in parse_settings, so a value without any
    is one command.
    """
    value = settings.get(STRATA_COMMANDS_SETTING, "").strip()
    if "`" not in value:
        return [value] if value else []
    return [c.strip() for c in re.findall(r"`([^`]+)`", value) if c.strip()]


INTEGRATION_SETTING = "Integration branch"
DEFAULT_INTEGRATION = "main"


def integration_branch(settings):
    """Return the branch agents merge into: the "Integration branch" setting, or main.

    Only the first word counts, without backticks or a refs/heads/ prefix:
    "`develop` (GitHub default)" gives "develop".
    """
    value = (settings or {}).get(INTEGRATION_SETTING, "").replace("`", " ").strip()
    word = value.split()[0] if value else ""
    if word.startswith("refs/heads/"):
        word = word[len("refs/heads/"):]
    if word.startswith("origin/"):
        word = word[len("origin/"):]
    return word or DEFAULT_INTEGRATION


def plane_key(settings):
    """Return the Plane project identifier in upper case, or "" when it is not set.

    Only the first word counts: "PAPERPLANE (main project)" gives "PAPERPLANE".
    """
    match = re.search(r"[A-Za-z0-9]+", settings.get("Plane project", ""))
    return match.group().upper() if match else ""


TRAIN_SETTING = "Merge train"


def merge_train(settings):
    """Whether finished branches are merged by a merge train: only when set to on."""
    match = re.match(r"\W*([A-Za-z]+)", (settings or {}).get(TRAIN_SETTING, ""))
    return bool(match) and match.group(1).lower() == "on"


def no_test_run(settings, files):
    """Whether every one of files matches the "No-test-run files" setting."""
    value = settings.get("No-test-run files", "")
    patterns = re.findall(r"`([^`]+)`", value) or [p.strip() for p in value.split(",") if p.strip()]
    return bool(files) and bool(patterns) and all(
        any(fnmatch.fnmatch(f, p) for p in patterns) for f in files)
