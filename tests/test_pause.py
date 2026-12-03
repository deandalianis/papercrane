"""Tests for the pause state and the hooks that use it.

Run: python -m unittest discover -s tests
"""

import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest

HOOKS = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "hooks")
sys.path.insert(0, HOOKS)

import pause_state  # noqa: E402
from guard_git import check  # noqa: E402

AGENTS = "## Workflow settings\n\n- Owner: Dean\n- Plane project: DRY\n- Test command: t\n"


def git(folder, *args):
    subprocess.run(["git", "-C", folder] + list(args), check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


class PauseStateTest(unittest.TestCase):
    def setUp(self):
        self.base = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.base, ignore_errors=True)
        self.repo = os.path.join(self.base, "repo")
        os.makedirs(self.repo)
        git(self.repo, "init", "-b", "main")
        git(self.repo, "-c", "user.name=t", "-c", "user.email=t@t", "commit",
            "--allow-empty", "-m", "start")
        with open(os.path.join(self.repo, "AGENTS.md"), "w", encoding="utf-8") as f:
            f.write(AGENTS)
        self.tree = os.path.join(self.base, "repo-12")
        git(self.repo, "worktree", "add", "-b", "dry-12-wash", self.tree)
        # The worktree has no AGENTS.md of its own until committed; copy it in.
        shutil.copy(os.path.join(self.repo, "AGENTS.md"), self.tree)

    def test_worktree_and_folder_share_one_state(self):
        self.assertEqual(pause_state.store_path(self.repo), pause_state.store_path(self.tree))
        self.assertEqual(pause_state.current_branch(self.tree), "dry-12-wash")
        self.assertEqual(pause_state.item_of("dry-12-wash", "DRY"), "DRY-12")
        self.assertIsNone(pause_state.item_of("main", "DRY"))

    def test_project_pause_stop_and_resume(self):
        self.assertEqual(pause_state.notice_for(self.tree), "")
        pause_state.pause(self.repo, reason="lunch", by="Dean", keep_going=True)
        notice = pause_state.notice_for(self.tree)
        self.assertIn("DRY-12 is paused", notice)
        self.assertIn("stopped DRY-12 --where", notice)
        self.assertIn("start no item", pause_state.item_pause_reason(self.repo, "dry-13-x"))

        pause_state.stopped(self.tree, "DRY-12", "tests next", "local_1")
        self.assertIn("stopping point is recorded", pause_state.notice_for(self.tree))

        lifted, go_on = pause_state.resume(self.repo)
        self.assertTrue(lifted["all"]["keep_going"])
        self.assertEqual([k for k, _e in go_on], ["DRY-12"])
        self.assertEqual(go_on[0][1]["stopped"]["where"], "tests next")
        self.assertEqual(pause_state.load(self.repo), {"all": None, "items": {}})
        self.assertEqual(pause_state.notice_for(self.tree), "")

    def test_item_pause_outlasts_project_resume(self):
        pause_state.pause(self.repo, item="DRY-12", reason="waiting on art")
        pause_state.pause(self.repo)
        self.assertIn("start no item", pause_state.item_pause_reason(self.repo, None))
        pause_state.resume(self.repo)
        scope, _entry = pause_state.paused_entry(pause_state.load(self.repo), "DRY-12")
        self.assertEqual(scope, "item")
        self.assertIn("DRY-12 is paused", pause_state.item_pause_reason(self.repo, "dry-12-wash"))
        self.assertIsNone(pause_state.item_pause_reason(self.repo, "dry-13-x"))
        pause_state.resume(self.repo, item="DRY-12")
        self.assertFalse(pause_state.anything_paused(pause_state.load(self.repo)))

    def test_stopped_needs_a_pause(self):
        with self.assertRaises(RuntimeError):
            pause_state.stopped(self.tree, "DRY-12", "x")
        with self.assertRaises(RuntimeError):
            pause_state.resume(self.repo)

    def test_command_line(self):
        tool = os.path.join(HOOKS, "pause_state.py")

        def run(*args):
            return subprocess.run([sys.executable, tool, "--cwd", self.tree] + list(args),
                                  capture_output=True, text=True, encoding="utf-8")

        self.assertIn("Nothing is paused", run("status").stdout)
        self.assertEqual(run("pause", "--item", "dry-12").returncode, 0)
        self.assertIn("DRY-12 is paused (item)", run("status", "--item", "DRY-12").stdout)
        self.assertEqual(run("stopped", "DRY-12", "--where", "half done").returncode, 0)
        out = run("resume", "--item", "DRY-12").stdout
        self.assertIn("Tell DRY-12 to go on from: half done", out)
        self.assertEqual(json.loads(run("status", "--json").stdout)["items"], {})

    def test_guard_refuses_worktree_add_while_paused(self):
        reasons = {"dry-13-new": "paused"}

        def pause_reason(_folder, branch):
            return reasons.get(branch)

        self.assertEqual(check("git worktree add -b dry-13-new ../r-13 origin/main", "DRY",
                               pause_reason=pause_reason), "paused")
        self.assertEqual(check("git worktree add ../r-13 dry-13-new", "DRY",
                               pause_reason=pause_reason), "paused")
        self.assertIsNone(check("git worktree add -b dry-14-other ../r-14 origin/main",
                                "DRY", pause_reason=pause_reason))
        self.assertIsNone(check("git worktree list", "DRY", pause_reason=pause_reason))

    def test_hook_prints_notice(self):
        pause_state.pause(self.repo)
        out = subprocess.run(
            [sys.executable, os.path.join(HOOKS, "pause_notice.py")],
            input=json.dumps({"cwd": self.tree}), capture_output=True, text=True,
            encoding="utf-8").stdout
        self.assertIn("work is paused", out)


if __name__ == "__main__":
    unittest.main()
