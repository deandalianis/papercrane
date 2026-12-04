"""A stand-in for the Claude Code CLI in the Strata runner's tests.

It reads the brief from stdin and acts on its first word:
  write <name>    create <name> in the current folder and report success
  sleep <seconds> sleep, then report success
  error           report an error result
  garbage         print text that is not JSON
  deny            report success with one refused Bash call
"""

import json
import sys
import time


def result(is_error=False, text="ok", denials=()):
    print(json.dumps({
        "type": "result", "is_error": is_error, "result": text, "num_turns": 2,
        "permission_denials": [{"tool_name": name} for name in denials],
    }))


def main():
    words = sys.stdin.read().split()
    action = words[0] if words else ""
    if action == "write":
        with open(words[1], "w", encoding="utf-8") as handle:
            handle.write("written\n")
        result(text="wrote " + words[1])
    elif action == "sleep":
        time.sleep(float(words[1]))
        result()
    elif action == "error":
        result(is_error=True, text="it broke")
    elif action == "garbage":
        print("this is not json at all")
    elif action == "deny":
        result(denials=["Bash"])
    else:
        result()


if __name__ == "__main__":
    main()
