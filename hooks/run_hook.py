"""Run one of the plugin's hooks from the newest installed copy.

A chat keeps the hook commands it started with, so after an update it would go on with the
old copy until the Claude app restarts. hooks.json therefore names this script, which hands
the event on to the same hook in the newest copy. If that copy fails, the chat's own copy
runs instead, so a bad release can't break the chats that run.

    python run_hook.py <name of a script in this folder, without .py>
"""

import os
import runpy
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

from update_notice import installed_record, own_version, version_tuple  # noqa: E402


def newest(name):
    """The same hook in a newer installed copy, or None."""
    version, where = installed_record()
    own = own_version()
    if not (version_tuple(version) and version_tuple(own) and where) or version_tuple(version) <= version_tuple(own):
        return None
    script = os.path.join(where, "hooks", name + ".py")
    return script if os.path.isfile(script) else None


def run(script, event, strict):
    """Return (exit code, output, errors) of a hook. A strict one reports its own bugs with 1."""
    env = dict(os.environ, CLAUDE_PLUGIN_ROOT=os.path.dirname(os.path.dirname(script)))
    env.pop("DEAN_WORKFLOW_STRICT_HOOK", None)
    if strict:
        env["DEAN_WORKFLOW_STRICT_HOOK"] = "1"
    done = subprocess.run([sys.executable, script], input=event, capture_output=True, env=env, timeout=12)
    return done.returncode, done.stdout, done.stderr


def worked(name, code, err):
    """Whether a hook did its work. Python itself exits with 2 too, for a script it can't run."""
    return code == 0 or code == 2 and name == "guard_git" and err.startswith(b"dean-agent-workflow: ")


def main(name):
    own, newer = os.path.join(HERE, name + ".py"), newest(name)
    if newer is None:  # the usual case, without the cost of a second Python
        runpy.run_path(own, run_name="__main__")
        return 0
    event = sys.stdin.buffer.read()
    for script in (newer, own):
        try:
            code, out, err = run(script, event, strict=script == newer)
        except (OSError, subprocess.TimeoutExpired) as error:
            code, out, err = 1, b"", str(error).encode()
        if worked(name, code, err) or script == own:
            sys.stdout.buffer.write(out)
            sys.stderr.buffer.write(err)
            return code
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1]))
