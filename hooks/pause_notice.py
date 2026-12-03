"""UserPromptSubmit hook: remind a session, on every message, that work is paused.

Prints nothing outside workflow projects and nothing while no work is paused. The
pause state is kept by pause_state.py (pause-work skill).
"""

import json
import sys

from pause_state import notice_for


def main():
    try:
        event = json.loads(sys.stdin.buffer.read().decode("utf-8"))
    except (ValueError, OSError):
        return 0
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    try:
        sys.stdout.write(notice_for(event.get("cwd")))
    except Exception as error:  # never block a prompt because of this notice
        sys.stderr.write("dean-agent-workflow: pause notice failed: %s\n" % error)
    return 0


if __name__ == "__main__":
    sys.exit(main())
