"""UserPromptSubmit hook: tell a chat that an update can be installed (update-workflow skill).

Prints nothing outside workflow projects, while an update is going on, and once the owner
was asked about these versions.
"""

import json
import sys

from update_flow import offer


def main():
    try:
        event = json.loads(sys.stdin.buffer.read().decode("utf-8"))
    except (ValueError, OSError):
        return 0
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    try:
        sys.stdout.write(offer(event.get("cwd")))
    except Exception as error:  # never block a prompt because of this notice
        sys.stderr.write("dean-agent-workflow: looking for updates failed: %s\n" % error)
    return 0


if __name__ == "__main__":
    sys.exit(main())
