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


def run(script, event):
    """Return (exit code, output, errors) of a hook."""
    env = dict(os.environ, CLAUDE_PLUGIN_ROOT=os.path.dirname(os.path.dirname(script)))
    done = subprocess.run([sys.executable, script], input=event, capture_output=True, env=env, timeout=12)
    return done.returncode, done.stdout, done.stderr


def main(name):
    own, newer = os.path.join(HERE, name + ".py"), newest(name)
    if newer is None:  # the usual case, without the cost of a second Python
        runpy.run_path(own, run_name="__main__")
        return 0
    event = sys.stdin.buffer.read()
    for script in (newer, own):
        try:
            code, out, err = run(script, event)
        except (OSError, subprocess.TimeoutExpired) as error:
            code, out, err = 1, b"", str(error).encode()
        # 0 lets the call through and 2 refuses it. Anything else is a hook that broke.
        if code in (0, 2) or script == own:
            sys.stdout.buffer.write(out)
            sys.stderr.buffer.write(err)
            return code
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1]))
