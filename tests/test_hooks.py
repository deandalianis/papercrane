"""Tests for the plugin's hooks. Run: python -m unittest discover -s tests"""

import json
import os
import subprocess
import sys
import tempfile
import unittest

HOOKS = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "hooks")
sys.path.insert(0, HOOKS)

from guard_git import check  # noqa: E402
from workflow_settings import parse_settings  # noqa: E402

AGENTS = """# Guide

## Workflow settings

- Owner: Dean
- Plane project: PAPERPLANE
- Test command: `python tools/run_tests.py`
- No-test-run files: `*.md`

## Folder layout
- Not a setting: here
"""


class SettingsTest(unittest.TestCase):
    def test_reads_settings_and_strips_backticks(self):
        settings = parse_settings(AGENTS)
        self.assertEqual(settings["Owner"], "Dean")
        self.assertEqual(settings["Plane project"], "PAPERPLANE")
        self.assertEqual(settings["Test command"], "python tools/run_tests.py")
        self.assertNotIn("Not a setting", settings)

    def test_no_section_means_workflow_off(self):
        self.assertIsNone(parse_settings("# Guide\n\n## Other\n- Owner: x\n"))


class GuardTest(unittest.TestCase):
    def refused(self, command):
        return check(command, "PAPERPLANE") is not None

    def test_refuses_forbidden_commands(self):
        for command in [
            "git stash",
            "git stash push -m wip",
            "cd x && git stash pop",
            "git push --force origin HEAD:main",
            "git push -f origin main",
            "git push --force-with-lease",
            "git push origin +HEAD:main",
            "git branch -D paperplane-1-x",
            "git branch -d --force paperplane-1-x",
            "git worktree remove --force ../shop-1",
            "git -C \"D:/a b\" stash",
            'git commit -m "Add a thing"',
            "git commit -am 'Fix it'",
            'git commit -m"Add a thing"',
            'git commit -m "Bad subject" -m "Refs [PAPERPLANE-2]"',
            "git commit -m @'\nAdd a thing\n'@",
            "git --no-pager stash",
            '"C:/Program Files/Git/cmd/git.exe" stash',
            "GIT_TRACE=1 git stash",
            "git push origin :main",
            "git push --delete origin main",
            "echo hi; git stash",
        ]:
            with self.subTest(command=command):
                self.assertTrue(self.refused(command))

    def test_allows_workflow_commands(self):
        for command in [
            "git stash list",
            "git push origin HEAD:main",
            "git push -u origin paperplane-1-x",
            "git branch -d paperplane-1-x",
            "git branch -u origin/main paperplane-1-x",
            "git worktree remove ../shop-1",
            'git commit -m "[PAPERPLANE-12] Add a thing"',
            "git commit -m \"$(cat <<'EOF'\n[PAPERPLANE-12] Add a thing\n\nBody\nEOF\n)\"",
            "git commit --amend --no-edit",
            "git commit -F msg.txt",
            "git status && python -m unittest",
            "git log --oneline",
            'grep -n "never use git stash" AGENTS.md',
            "echo use git push --force never",
            'git commit -m "[PAPERPLANE-1] Fix push; git stash removed"',
            "git commit -m @'\n[PAPERPLANE-3] Add a thing\n\nBody\n'@",
            "cat > notes.md <<'EOF'\ngit stash\ngit push --force\nEOF\ngit status",
            "git push origin --delete paperplane-1-x",
        ]:
            with self.subTest(command=command):
                self.assertFalse(self.refused(command))

    def test_no_key_skips_the_commit_check(self):
        self.assertIsNone(check('git commit -m "Add"', ""))

    def test_dash_c_uses_that_repositorys_settings(self):
        keys = {None: "PAPERPLANE", "../other": None}
        key_for = keys.get
        self.assertIsNone(check('git -C ../other commit -m "Add"', key_for))
        self.assertIsNone(check("git -C ../other stash", key_for))
        self.assertIsNotNone(check('git commit -m "Add"', key_for))


class HookProcessTest(unittest.TestCase):
    """Runs the hook scripts as Claude Code does: JSON on stdin."""

    def setUp(self):
        self.folder = tempfile.mkdtemp()
        os.mkdir(os.path.join(self.folder, ".git"))
        self.sub = os.path.join(self.folder, "src")
        os.mkdir(self.sub)

    def run_hook(self, name, event):
        return subprocess.run(
            [sys.executable, os.path.join(HOOKS, name)],
            input=json.dumps(event), capture_output=True, text=True, check=False,
        )

    def write_agents(self, text):
        with open(os.path.join(self.folder, "AGENTS.md"), "w", encoding="utf-8") as handle:
            handle.write(text)

    def test_guard_blocks_only_in_projects_that_use_the_workflow(self):
        event = {"cwd": self.sub, "tool_name": "Bash", "tool_input": {"command": "git stash"}}
        self.assertEqual(self.run_hook("guard_git.py", event).returncode, 0)
        self.write_agents(AGENTS)
        result = self.run_hook("guard_git.py", event)
        self.assertEqual(result.returncode, 2)
        self.assertIn("stash", result.stderr)

    def test_session_start_prints_rules_only_when_on(self):
        event = {"cwd": self.sub, "hook_event_name": "SessionStart"}
        self.assertEqual(self.run_hook("session_start.py", event).stdout, "")
        self.write_agents(AGENTS)
        out = self.run_hook("session_start.py", event).stdout
        self.assertIn("[PAPERPLANE-<number>]", out)
        self.assertIn("Owner: Dean", out)
        self.assertNotIn("lack", out)

    def test_session_start_names_missing_settings(self):
        self.write_agents("## Workflow settings\n\n- Owner: Dean\n")
        out = self.run_hook("session_start.py", {"cwd": self.folder}).stdout
        self.assertIn("lack: Plane project, Test command", out)


if __name__ == "__main__":
    unittest.main()
