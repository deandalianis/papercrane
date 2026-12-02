"""PreToolUse hook: refuse Git commands the workflow forbids.

Works only in a repository whose AGENTS.md has a "Workflow settings" section.
Refuses, with exit code 2 and a reason on stderr:
- git stash (other than list and show), because all worktrees share one stash;
- a forced push, or a push that deletes main;
- git branch -D, or a forced branch delete;
- git worktree remove --force;
- git commit -m whose subject does not start with "[KEY-<number>]".

Only git in command position counts, so text that merely mentions git (in quotes, in
an echo or a grep, or in a heredoc) is not refused.
"""

import json
import os
import re
import sys

from workflow_settings import load_settings, plane_key

_SEPARATORS = ";&|()`\n"
_GLOBAL_WITH_VALUE = ("-C", "-c", "--git-dir", "--work-tree", "--namespace", "--exec-path")


def split_commands(command):
    """Split a shell command line into commands, each a list of words.

    Quotes group words and are removed; separators inside quotes do not split.
    Heredoc bodies are skipped. Backslashes outside quotes are kept, for Windows paths.
    """
    commands, words = [], []
    word, in_word = "", False
    i, n = 0, len(command)
    heredocs = []

    def end_word():
        nonlocal word, in_word
        if in_word:
            words.append(word)
        word, in_word = "", False

    def end_command():
        end_word()
        if words:
            commands.append(list(words))
        words.clear()

    while i < n:
        ch = command[i]
        if ch in "'\"":
            end = i + 1
            while end < n and command[end] != ch:
                if ch == '"' and command[end] == "\\" and end + 1 < n:
                    end += 1
                end += 1
            word += command[i + 1:end].replace('\\"', '"') if ch == '"' else command[i + 1:end]
            in_word = True
            i = end + 1
            continue
        if command.startswith("<<", i) and not command.startswith("<<<", i):
            match = re.match(r"<<-?\s*(['\"]?)([A-Za-z_][\w-]*)\1", command[i:])
            if match:
                end_word()
                heredocs.append(match.group(2))
                i += match.end()
                continue
        if ch == "\n" and heredocs:
            end_command()
            i += 1
            while heredocs and i < n:
                line_end = command.find("\n", i)
                line_end = n if line_end == -1 else line_end
                if command[i:line_end].strip() == heredocs[0]:
                    heredocs.pop(0)
                i = line_end + 1
            continue
        if ch in _SEPARATORS:
            end_command()
            i += 1
            continue
        if ch.isspace():
            end_word()
            i += 1
            continue
        word += ch
        in_word = True
        i += 1
    end_command()
    return commands


def _is_git(word):
    name = re.split(r"[\\/]", word)[-1].lower()
    return name in ("git", "git.exe")


def parse_git(words):
    """Return (subcommand, arguments, -C path or None) for a git command, else None."""
    start = 0
    while start < len(words) and re.match(r"^[A-Za-z_]\w*=", words[start]):
        start += 1
    if start >= len(words) or not _is_git(words[start]):
        return None
    i, folder = start + 1, None
    while i < len(words) and words[i].startswith("-"):
        if words[i] in _GLOBAL_WITH_VALUE:
            if words[i] == "-C" and i + 1 < len(words):
                folder = words[i + 1] if folder is None else os.path.join(folder, words[i + 1])
            i += 2
        else:
            i += 1
    if i >= len(words):
        return None
    return words[i], words[i + 1:], folder


def _short_flag(args, letter):
    return any(re.fullmatch(r"-[A-Za-z]*" + letter + r"[A-Za-z]*", a) for a in args)


def first_message(args):
    """Return the text of the first -m or --message, or None."""
    for i, arg in enumerate(args):
        if arg == "--message" or re.fullmatch(r"-[A-Za-z]*m", arg):
            return args[i + 1] if i + 1 < len(args) else ""
        if arg.startswith("--message="):
            return arg[len("--message="):]
        match = re.fullmatch(r"-[A-Za-ln-z]*m(.+)", arg)
        if match:
            return match.group(1)
    return None


def subject_of(message):
    """Return the first line of a commit message, unwrapping $(cat <<EOF ...) and @'...'@."""
    text = message.strip()
    if text.startswith("$(") and "\n" in text:
        text = text.split("\n", 1)[1]
    text = text.lstrip("@").strip()
    return text.split("\n", 1)[0].strip()


def check(command, key_for):
    """Return the reason to refuse command, or None to let it run.

    key_for(folder) gives the Plane key for the repository at folder (None means the
    current folder), or "" when that repository does not use the workflow. A plain
    string is used for every folder.
    """
    if isinstance(key_for, str):
        fixed = key_for
        key_for = lambda _folder: fixed  # noqa: E731
    for words in split_commands(command):
        parsed = parse_git(words)
        if parsed is None:
            continue
        sub, args, folder = parsed
        key = key_for(folder)
        if key is None:
            continue
        if sub == "stash" and (not args or args[0] not in ("list", "show")):
            return "Do not use git stash: all worktrees share one stash. Commit on your branch."
        if sub == "push":
            forced = any(a.startswith("--force") for a in args) or _short_flag(args, "f")
            if forced or any(a.startswith("+") for a in args):
                return (
                    "Never force a push. If the push to main was rejected, fetch, rebase "
                    "on origin/main and push again (merge-branch skill)."
                )
            deleting = "--delete" in args or _short_flag(args, "d")
            if any(a in (":main", ":refs/heads/main") for a in args) or (
                deleting and "main" in args
            ):
                return "Never delete main on the remote."
        if sub == "branch":
            delete = "--delete" in args or _short_flag(args, "d")
            forced = "--force" in args or _short_flag(args, "f")
            if _short_flag(args, "D") or (delete and forced):
                return (
                    "Do not force-delete a branch. Set its upstream to origin/main and "
                    "use git branch -d, which refuses unmerged work."
                )
        if sub == "worktree" and args and args[0] == "remove":
            if "--force" in args or _short_flag(args[1:], "f"):
                return (
                    "Do not force-remove a worktree. Check git status --short --ignored "
                    "in it, and tell the owner if files would be lost."
                )
        if sub == "commit" and key:
            message = first_message(args)
            if message is not None and not re.match(
                r"\[" + re.escape(key) + r"-\d+\]", subject_of(message)
            ):
                return (
                    "Every commit subject starts with its work item: [" + key
                    + "-<number>] <summary>. If no item covers this change, ask for one."
                )
    return None


def main():
    try:
        event = json.loads(sys.stdin.buffer.read().decode("utf-8"))
    except (ValueError, OSError):
        return 0
    command = (event.get("tool_input") or {}).get("command")
    if not isinstance(command, str) or "git" not in command:
        return 0
    cwd = event.get("cwd") or os.getcwd()

    def key_for(folder):
        settings, _root = load_settings(os.path.join(cwd, folder) if folder else cwd)
        return None if settings is None else plane_key(settings)

    reason = check(command, key_for)
    if reason:
        sys.stderr.write("dean-agent-workflow: " + reason + "\n")
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
