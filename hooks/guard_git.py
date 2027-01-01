"""PreToolUse hook: refuse Git commands the workflow forbids.

Works only in a repository whose AGENTS.md has a "Workflow settings" section.
Refuses, with exit code 2 and a reason on stderr:
- git stash (other than list and show), because all worktrees share one stash;
- a forced push, a push with --mirror, or a push that deletes main or the
  integration branch;
- when the project's integration branch (Workflow settings "Integration branch") is not
  main: any push that updates main on a remote (main:main, HEAD:main, x:refs/heads/main,
  --all, --branches), because main then changes only by the owner's own merge;
- git update-ref of main or the integration branch (deleting or moving it);
- git branch -D or a forced branch delete of anything but an item branch
  (<key>-<number>-...), deleting main or the integration branch, and moving either
  with git branch -f/--force/-M/-C;
  (git worktree remove --force is allowed: archive-session checks for files first);
- git worktree add while the project, or the item the branch is for, is paused
  (pause-work skill);
- git -c alias.* (or --config-env alias.*), which could hide any of the above;
- a commit whose subject does not start with "[KEY-<number>]", from -m/--message,
  from -F - with a heredoc, or from -F <file> when the file can be read
  (--fixup and --squash are allowed);
- in the repository's main folder only (not in a linked worktree): git reset --hard,
  git clean -f, git checkout -- <paths> / git checkout . / git checkout -f, and
  git restore <paths>, because those discard changes there.

Only git in command position counts, so text that merely mentions git (in quotes, in
an echo or a grep, or in a heredoc body) is not refused. Command position is found
after shell keywords and wrappers (then, do, else, {, !, command, exec, time, env,
xargs, sudo, nohup, nice, VAR=value), and the script given to bash/sh -c, cmd /c and
powershell/pwsh -Command (or -EncodedCommand) is checked the same way.

The hook reads the command from tool_input.command (or cmd or script), so it serves
Bash, PowerShell and mcp__terminal__run_in_terminal alike. If the hook itself fails it
says so on stderr and lets the command run rather than blocking every command.
"""

import base64
import json
import os
import re
import sys

from workflow_settings import (
    DEFAULT_INTEGRATION, find_repository_root, integration_branch, load_settings, plane_key,
)

_SEPARATORS = ";&|()`\n"
_GLOBAL_WITH_VALUE = (
    "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--exec-path", "--config-env",
)
_KEYWORDS = {"if", "then", "do", "else", "elif", "while", "until", "{", "!"}
# Wrapper programs that run the command after them, with their options that take a value.
_WRAPPERS = {
    "command": set(),
    "exec": {"-a"},
    "time": set(),
    "nohup": set(),
    "nice": {"-n", "--adjustment"},
    "env": {"-u", "--unset", "-C", "--chdir"},
    "sudo": {"-u", "-g", "-h", "-p", "-C", "-D", "-r", "-t", "-U", "-T"},
    "xargs": {
        "-I", "-n", "-P", "-d", "-E", "-L", "-s", "-a",
        "--max-args", "--max-procs", "--delimiter", "--arg-file", "--max-lines",
        "--max-chars", "--eof", "--replace",
    },
}
_SHELLS = {"bash", "sh", "zsh", "dash", "ksh"}
_POWERSHELL_WITH_VALUE = {
    "-executionpolicy", "-ep", "-ex", "-windowstyle", "-w", "-version", "-v",
    "-configurationname", "-outputformat", "-of", "-o", "-inputformat", "-if", "-i",
    "-workingdirectory", "-wd", "-psconsolefile", "-custompipename", "-settingsfile",
}
_MAX_DEPTH = 4

_MAIN_FOLDER = (
    "Work happens in item worktrees; ask the owner before discarding changes in the "
    "repository folder."
)


class _Command(list):
    """The words of one command, with the bodies of its heredocs."""

    def __init__(self):
        super().__init__()
        self.heredocs = []


def split_commands(command):
    """Split a shell command line into commands, each a list of words.

    Quotes group words and are removed; separators inside quotes do not split.
    Heredoc bodies are not words: they are kept in the command's .heredocs list.
    Backslashes outside quotes are kept, for Windows paths.
    """
    commands = []
    words = _Command()
    word, in_word = "", False
    i, n = 0, len(command)
    pending = []  # (delimiter, command the heredoc belongs to)

    def end_word():
        nonlocal word, in_word
        if in_word:
            words.append(word)
        word, in_word = "", False

    def end_command():
        nonlocal words
        end_word()
        if words:
            commands.append(words)
        words = _Command()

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
                pending.append((match.group(2), words))
                i += match.end()
                continue
        if ch == "\n" and pending:
            end_command()
            i += 1
            body = []
            while pending and i < n:
                line_end = command.find("\n", i)
                line_end = n if line_end == -1 else line_end
                line = command[i:line_end]
                if line.strip() == pending[0][0]:
                    pending.pop(0)[1].heredocs.append("\n".join(body))
                    body = []
                else:
                    body.append(line)
                i = line_end + 1
            if pending:
                pending[0][1].heredocs.append("\n".join(body))
                pending = []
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


def _program(word):
    name = re.split(r"[\\/]", word)[-1].lower()
    return name[:-4] if name.endswith(".exe") else name


def _is_git(word):
    return _program(word) == "git"


def _is_assignment(word):
    return re.match(r"^[A-Za-z_]\w*=", word) is not None


def command_words(words):
    """Return the words from the command's program on, skipping keywords and wrappers.

    Returns (words, assignments); words is empty when nothing is run (command -v).
    """
    i, n, assignments = 0, len(words), []
    while i < n:
        word = words[i]
        if _is_assignment(word):
            assignments.append(word)
            i += 1
            continue
        if word in _KEYWORDS:
            i += 1
            continue
        program = _program(word)
        if program in _WRAPPERS:
            valued = _WRAPPERS[program]
            i += 1
            if program == "command" and i < n and words[i] in ("-v", "-V"):
                return [], assignments
            while i < n and words[i].startswith("-") and words[i] not in ("-", "--"):
                i += 2 if words[i] in valued else 1
            if i < n and words[i] == "--":
                i += 1
            continue
        break
    return words[i:], assignments


def _decode_powershell(text):
    try:
        return base64.b64decode(text).decode("utf-16-le", errors="replace")
    except (ValueError, TypeError):
        return ""


def inner_scripts(words):
    """Return the scripts a shell runs from its arguments (bash -c, cmd /c, pwsh -Command)."""
    if not words:
        return []
    program = _program(words[0])
    args = words[1:]
    if program in _SHELLS:
        i = 0
        while i < len(args):
            arg = args[i]
            if re.fullmatch(r"-[A-Za-z]*c[A-Za-z]*", arg):
                return args[i + 1:i + 2]
            if arg in ("-o", "+o", "-O", "+O"):
                i += 2
                continue
            if arg.startswith(("-", "+")):
                i += 1
                continue
            break
        return []
    if program == "cmd":
        for i, arg in enumerate(args):
            if arg.lower() in ("/c", "/k", "/r"):
                return [" ".join(args[i + 1:])]
        return []
    if program in ("powershell", "pwsh"):
        i = 0
        while i < len(args):
            arg = args[i].lower()
            if re.fullmatch(r"[-/]c(o(m(m(a(n(d)?)?)?)?)?)?", arg):
                return [" ".join(args[i + 1:])]
            if re.fullmatch(r"[-/](e|ec|en|enc|encodedcommand)", arg):
                return [_decode_powershell(args[i + 1])] if i + 1 < len(args) else []
            if re.fullmatch(r"[-/]f(i(l(e)?)?)?", arg):
                return []
            if arg.startswith(("-", "/")):
                i += 2 if "-" + arg[1:] in _POWERSHELL_WITH_VALUE else 1
                continue
            return [" ".join(args[i:])]
        return []
    return []


def parse_git(words):
    """Return (subcommand, arguments, -C path or None, alias option) for git, else None.

    words must start at the program (see command_words). The alias option is the
    value of a -c alias.* or --config-env alias.* global option, or None.
    """
    if not words or not _is_git(words[0]):
        return None
    i, folder, alias = 1, None, None
    while i < len(words) and words[i].startswith("-"):
        option = words[i]
        if option.startswith("--config-env="):
            value = option[len("--config-env="):]
            if value.lower().startswith("alias."):
                alias = value
            i += 1
        elif option in _GLOBAL_WITH_VALUE:
            value = words[i + 1] if i + 1 < len(words) else ""
            if option == "-C" and value:
                folder = value if folder is None else os.path.join(folder, value)
            if option in ("-c", "--config-env") and value.lower().startswith("alias."):
                alias = value
            i += 2
        else:
            i += 1
    if i >= len(words):
        return ("", [], folder, alias) if alias else None
    return words[i].lower(), words[i + 1:], folder, alias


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


def message_file(args):
    """Return the file named by the first -F or --file ("-" is standard input), or None."""
    for i, arg in enumerate(args):
        if arg == "--file" or re.fullmatch(r"-[A-Za-z]*F", arg):
            return args[i + 1] if i + 1 < len(args) else None
        if arg.startswith("--file="):
            return arg[len("--file="):]
        match = re.fullmatch(r"-[A-EG-Za-z]*F(.+)", arg)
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


def first_line(text):
    """Return the first line of text that is not blank."""
    for line in text.splitlines():
        if line.strip():
            return line.strip()
    return ""


def _commit_subject(args, heredocs, folder, read_file):
    """Return the subject the commit will get, or None when it cannot be known here."""
    if any(a.startswith(("--fixup", "--squash")) for a in args):
        return None
    message = first_message(args)
    if message is not None:
        return subject_of(message)
    path = message_file(args)
    if path is None:
        return None
    if path == "-":
        return first_line(heredocs[0]) if heredocs else None
    text = read_file(folder, path)
    return None if text is None else first_line(text)


def _positional(args, with_value=()):
    result, i = [], 0
    while i < len(args):
        if args[i] in with_value:
            i += 2
            continue
        if not args[i].startswith("-"):
            result.append(args[i])
        i += 1
    return result


def _protected(integration):
    """The branches agents must never delete or move: main and the integration branch."""
    return ["main"] + ([integration] if integration != "main" else [])


def _branch_name(ref):
    """The branch a ref names: refs/heads/x and heads/x give x."""
    for prefix in ("refs/heads/", "heads/"):
        if ref.startswith(prefix):
            return ref[len(prefix):]
    return ref


def _names_any(args, branches):
    return next((_branch_name(a) for a in args if _branch_name(a) in branches), None)


_PUSH_WITH_VALUE = ("--repo", "-o", "--push-option", "--receive-pack", "--exec")


def _push_destinations(args):
    """The remote branches a push's refspecs update ("" for a refspec without a source).

    A refspec without ":" updates the remote branch of the same name; HEAD alone is
    left out, since its name depends on the checked-out branch.
    """
    refspecs = _positional(args, _PUSH_WITH_VALUE)[1:]
    destinations = []
    for spec in refspecs:
        spec = spec.lstrip("+")
        if ":" in spec:
            destinations.append(_branch_name(spec.split(":", 1)[1]))
        elif spec != "HEAD":
            destinations.append(_branch_name(spec))
    return destinations


def _worktree_branch(args):
    """The branch a `git worktree add` makes or checks out, or None."""
    for i, a in enumerate(args):
        if a in ("-b", "-B") and i + 1 < len(args):
            return args[i + 1]
        if a.startswith(("-b", "-B")) and len(a) > 2:
            return a[2:]
    names = _positional(args[1:], ("--reason",))
    return names[1] if len(names) > 1 else (names[0] if names else None)


def _check_git(sub, args, folder, heredocs, key, in_main_folder, read_file,
               pause_reason=None, integration=DEFAULT_INTEGRATION):
    protected = _protected(integration)
    if sub == "worktree" and args and args[0] == "add" and pause_reason:
        reason = pause_reason(folder, _worktree_branch(args))
        if reason:
            return reason
    if sub == "stash" and (not args or args[0].lower() not in ("list", "show")):
        return "Do not use git stash: all worktrees share one stash. Commit on your branch."
    if sub == "push":
        forced = any(a.startswith("--force") for a in args) or _short_flag(args, "f")
        if forced or any(a.startswith("+") for a in args):
            return (
                "Never force a push. If the push to " + integration + " was rejected, "
                "fetch, rebase on origin/" + integration + " and push again "
                "(merge-branch skill)."
            )
        if "--mirror" in args:
            return "Never push with --mirror: it can overwrite or delete every branch on the remote."
        deleting = "--delete" in args or _short_flag(args, "d")
        refspecs = _positional(args, _PUSH_WITH_VALUE)[1:]
        removed = [_branch_name(r[1:]) for r in refspecs if r.startswith(":")]
        if deleting:
            removed += [_branch_name(r) for r in refspecs]
        removed = next((r for r in removed if r in protected), None)
        if removed:
            return "Never delete " + removed + " on the remote."
        if integration != "main" and not deleting:
            all_branches = any(a in ("--all", "--branches") for a in args)
            if all_branches or "main" in _push_destinations(args):
                return (
                    "Never push to main in this project: main changes only by the "
                    "owner's manual merge of " + integration + ". Push to " + integration
                    + " (git push origin HEAD:" + integration + ", merge-branch skill)."
                )
    if sub == "update-ref":
        target = _names_any(_positional(args, ("-m",))[:1], protected)
        if target and ("-d" in args or "--delete" in args):
            return "Never delete " + target + "."
        if target and "--stdin" not in args:
            return "Never move " + target + " with git update-ref: it changes only by merging."
    if sub == "branch":
        delete = "--delete" in args or _short_flag(args, "d")
        forced = "--force" in args or _short_flag(args, "f")
        names = _positional(args, ("-u", "--set-upstream-to"))
        if _short_flag(args, "D") or (delete and forced):
            item = re.compile(re.escape(key) + r"-\d+(-|$)", re.I)
            if not names or not all(item.match(n) for n in names):
                return (
                    "Force-delete only item branches (" + key.lower() + "-<number>-...), "
                    "after archive-session's checks. For any other branch, set its "
                    "upstream to origin/" + integration + " and use git branch -d, or "
                    "ask the owner."
                )
        if delete:
            removed = _names_any(names, protected)
            if removed:
                return "Never delete " + removed + "."
        renaming = _short_flag(args, "M") or _short_flag(args, "C")
        moved = (names[:1] if forced else []) + (names[-1:] if renaming else [])
        moved = next((n for n in moved if _branch_name(n) in protected), None)
        if moved:
            if moved == "main" and integration != "main":
                how = "main changes only by the owner's manual merge of " + integration + "."
            else:
                how = moved + " changes only by merging an item branch (merge-branch skill)."
            return "Never move or overwrite " + moved + " with git branch. " + how
    if sub in ("reset", "clean", "checkout", "restore") and in_main_folder(folder):
        if sub == "reset" and "--hard" in args:
            return "Do not run git reset --hard in the repository folder. " + _MAIN_FOLDER
        if sub == "clean":
            dry = "--dry-run" in args or _short_flag(args, "n")
            if not dry and ("--force" in args or _short_flag(args, "f")):
                return "Do not run git clean in the repository folder. " + _MAIN_FOLDER
        if sub == "checkout":
            paths = args[args.index("--") + 1:] if "--" in args else []
            forced = "--force" in args or _short_flag(args, "f")
            if paths or "." in args or forced:
                return "Do not discard changes with git checkout in the repository folder. " + _MAIN_FOLDER
        if sub == "restore":
            staged = "--staged" in args or _short_flag(args, "S")
            worktree = "--worktree" in args or _short_flag(args, "W")
            paths = _positional(args, ("-s", "--source"))
            if paths and (worktree or not staged):
                return "Do not discard changes with git restore in the repository folder. " + _MAIN_FOLDER
    if sub == "commit" and key:
        subject = _commit_subject(args, heredocs, folder, read_file)
        if subject is not None and not re.match(r"\[" + re.escape(key) + r"-\d+\]", subject):
            return (
                "Every commit subject starts with its work item: [" + key
                + "-<number>] <summary>. If no item covers this change, ask for one."
            )
    return None


def check(command, key_for, in_main_folder=None, read_file=None, _depth=0,
          pause_reason=None, integration_for=None):
    """Return the reason to refuse command, or None to let it run.

    key_for(folder) gives the Plane key for the repository at folder (None means the
    current folder), or None when that repository does not use the workflow. A plain
    string is used for every folder. in_main_folder(folder) says whether folder is in
    the repository's main folder rather than a linked worktree (default: never).
    read_file(folder, path) returns a file's text or None (default: None).
    pause_reason(folder, branch) gives the reason a `git worktree add` of branch is
    refused while work is paused, or None (default: never refused).
    integration_for(folder) gives the repository's integration branch; a plain string is
    used for every folder (default: main).
    """
    if isinstance(key_for, str):
        fixed = key_for
        key_for = lambda _folder: fixed  # noqa: E731
    if not callable(integration_for):
        fixed_branch = integration_for or DEFAULT_INTEGRATION
        integration_for = lambda _folder: fixed_branch  # noqa: E731
    in_main_folder = in_main_folder or (lambda _folder: False)
    read_file = read_file or (lambda _folder, _path: None)
    for words in split_commands(command):
        program_words, assignments = command_words(words)
        if _depth < _MAX_DEPTH:
            for script in inner_scripts(program_words):
                reason = check(script, key_for, in_main_folder, read_file, _depth + 1,
                               pause_reason, integration_for)
                if reason:
                    return reason
        parsed = parse_git(program_words)
        if parsed is None:
            continue
        sub, args, folder, alias = parsed
        key = key_for(folder)
        if key is None:
            continue
        config_alias = any(
            re.match(r"GIT_CONFIG_(KEY_\d+|PARAMETERS)=", a) and "alias." in a.lower()
            for a in assignments
        )
        if alias or config_alias:
            return (
                "Do not define git aliases on the command line (-c alias.*): run the "
                "git command itself."
            )
        reason = _check_git(
            sub, args, folder, getattr(words, "heredocs", []), key, in_main_folder,
            read_file, pause_reason, integration_for(folder),
        )
        if reason:
            return reason
    return None


def native_path(path):
    """Turn a Git Bash path such as /d/x into D:/x on Windows; expand ~."""
    path = os.path.expanduser(path)
    if os.name == "nt":
        match = re.match(r"^/(?:cygdrive/)?([A-Za-z])(?:/(.*))?$", path)
        if match:
            return match.group(1).upper() + ":/" + (match.group(2) or "")
    return path


def command_of(tool_input):
    """Return the command line in a tool call's input, or None."""
    if not isinstance(tool_input, dict):
        return None
    for name in ("command", "cmd", "script"):
        if isinstance(tool_input.get(name), str):
            return tool_input[name]
    return None


def _may_run_git(command):
    lowered = command.lower()
    return "git" in lowered or re.search(r"[-/](e|ec|en|enc|encodedcommand)\s", lowered)


def main():
    try:
        event = json.loads(sys.stdin.buffer.read().decode("utf-8"))
    except (ValueError, OSError):
        return 0
    if not isinstance(event, dict):
        return 0
    tool_input = event.get("tool_input")
    command = command_of(tool_input)
    if command is None or not _may_run_git(command):
        return 0
    cwd = tool_input.get("cwd") if isinstance(tool_input.get("cwd"), str) else None
    cwd = native_path(cwd or event.get("cwd") or os.getcwd())

    def resolve(folder):
        """The folder a -C path names, or cwd when it is not in a repository."""
        if not folder:
            return cwd
        path = os.path.join(cwd, native_path(folder))
        if os.path.isdir(path) and find_repository_root(path) is not None:
            return path
        return cwd

    def key_for(folder):
        settings, _root = load_settings(resolve(folder))
        return None if settings is None else plane_key(settings)

    def integration_for(folder):
        settings, _root = load_settings(resolve(folder))
        return integration_branch(settings)

    def in_main_folder(folder):
        root = find_repository_root(resolve(folder))
        return root is not None and os.path.isdir(os.path.join(root, ".git"))

    def read_file(folder, path):
        try:
            with open(os.path.join(resolve(folder), native_path(path)),
                      encoding="utf-8-sig", errors="replace") as handle:
                return handle.read(65536)
        except (OSError, ValueError):
            return None

    def pause_reason(folder, branch):
        from pause_state import item_pause_reason
        try:
            return item_pause_reason(resolve(folder), branch)
        except RuntimeError as error:
            return "It can't be seen whether this work is paused. %s" % error

    reason = check(command, key_for, in_main_folder, read_file, pause_reason=pause_reason,
                   integration_for=integration_for)
    if reason:
        sys.stderr.write("dean-agent-workflow: " + reason + "\n")
        return 2
    return 0


def run():
    """Run main, but never let a bug in the hook block or break every command."""
    try:
        return main()
    except Exception as error:  # noqa: BLE001 - a guard bug must not stop all work
        if os.environ.get("DEAN_WORKFLOW_STRICT_HOOK"):
            raise  # run_hook.py then asks the chat's own copy
        text = "dean-agent-workflow: guard failed: %s: %s" % (type(error).__name__, error)
        sys.stderr.write(text + "\n")
        sys.stdout.write(json.dumps({"systemMessage": text}) + "\n")
        return 0


if __name__ == "__main__":
    sys.exit(run())
