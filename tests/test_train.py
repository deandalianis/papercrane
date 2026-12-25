"""Tests for the merge train's state, on real repositories.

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
from workflow_settings import merge_train, no_test_run  # noqa: E402

AGENTS = ("## Workflow settings\n\n- Owner: Dean\n- Plane project: DRY\n- Test command: t\n"
          "- Integration branch: `develop`\n- No-test-run files: `*.md`\n- Merge train: on\n")
TOOL = os.path.join(HOOKS, "train_state.py")


def git(folder, *args):
    done = subprocess.run(["git", "-C", folder, "-c", "user.name=t", "-c", "user.email=t@t"] + list(args),
                          capture_output=True, text=True, encoding="utf-8")
    if done.returncode:
        raise AssertionError("git %s: %s%s" % (" ".join(args), done.stdout, done.stderr))
    return done.stdout.strip()


def write(folder, name, text):
    path = os.path.join(folder, name)
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8", newline="\n") as handle:
        handle.write(text)


class SettingTest(unittest.TestCase):
    def test_off_unless_it_says_on(self):
        for value, want in (("on", True), ("On (since May)", True), ("`on`", True), ("off", False),
                            ("", False), ("one day", False), ("always", False)):
            with self.subTest(value=value):
                self.assertEqual(merge_train({"Merge train": value}), want)
        self.assertFalse(merge_train({}))
        self.assertFalse(merge_train(None))

    def test_files_that_need_no_test_run(self):
        only = {"No-test-run files": "*.md"}
        self.assertTrue(no_test_run(only, ["README.md", "docs/a b.md"]))
        self.assertFalse(no_test_run(only, ["README.md", "a.py"]))
        self.assertFalse(no_test_run(only, []))
        self.assertFalse(no_test_run({}, ["README.md"]))
        self.assertTrue(no_test_run({"No-test-run files": "`*.md`, `docs/*`"}, ["docs/a.png", "b.md"]))


class TrainTest(unittest.TestCase):
    def setUp(self):
        self.base = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.base, ignore_errors=True)
        origin = os.path.join(self.base, "origin.git")
        subprocess.run(["git", "init", "-q", "--bare", "-b", "develop", origin], check=True)
        self.repo = os.path.join(self.base, "repo")
        subprocess.run(["git", "clone", "-q", origin, self.repo], check=True, stderr=subprocess.DEVNULL)
        git(self.repo, "checkout", "-q", "-b", "develop")
        write(self.repo, "AGENTS.md", AGENTS)
        write(self.repo, "shared.txt", "one\n")
        git(self.repo, "add", "-A")
        git(self.repo, "commit", "-qm", "[DRY-1] Start")
        git(self.repo, "push", "-q", "-u", "origin", "develop")

    def item(self, number, name="work", files=None):
        """A worktree for an item, with one commit."""
        tree = os.path.join(self.base, "repo-%d" % number)
        git(self.repo, "worktree", "add", "-q", "-b", "dry-%d-%s" % (number, name), tree, "origin/develop")
        for path, text in (files or {"file%d.txt" % number: "x\n"}).items():
            write(tree, path, text)
        git(tree, "add", "-A")
        git(tree, "commit", "-qm", "[DRY-%d] Work" % number)
        return tree

    def run_tool(self, folder, *args):
        return subprocess.run([sys.executable, TOOL, "--cwd", folder] + list(args),
                              capture_output=True, text=True, encoding="utf-8")

    def ok(self, folder, *args):
        done = self.run_tool(folder, *args)
        self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
        return done.stdout

    def refused(self, folder, *args):
        done = self.run_tool(folder, *args)
        self.assertEqual(done.returncode, 1, done.stdout + done.stderr)
        return done.stderr

    def state(self):
        return json.loads(self.ok(self.repo, "status", "--json"))

    def drive(self, *numbers):
        """Merge the ready commits and push them, as the skill says."""
        train = os.path.join(self.base, "repo-train")
        if not os.path.isdir(train):
            git(self.repo, "worktree", "add", "-q", "--detach", train, "origin/develop")
        git(train, "checkout", "-q", "--detach", "origin/develop")
        for entry in self.state()["train"]["stack"]:
            if entry["item"] in ["DRY-%d" % n for n in numbers]:
                git(train, "merge", "-q", "--no-ff", "-m", "[%s] Merge %s" % (entry["item"], entry["branch"]), entry["commit"])
        git(train, "push", "-q", "origin", "HEAD:develop")

    def test_ready_start_push_end(self):
        a, b = self.item(12), self.item(13)
        self.assertIn("DRY-12 is ready", self.ok(a, "ready", "--session", "s12"))
        self.ok(b, "ready", "DRY-13")
        out = self.ok(self.repo, "start", "--session", "s1")
        self.assertIn("DRY-12", out)
        self.assertIn(git(a, "rev-parse", "HEAD"), out)
        self.assertLess(out.index("DRY-12"), out.index("DRY-13"))
        self.assertIn("s1", self.refused(self.repo, "start", "--session", "s2"))
        c = self.item(14)
        self.assertIn("train is running", self.ok(c, "ready"))
        self.drive(12, 13)
        out = self.ok(self.repo, "end")
        self.assertIn("Merged: DRY-12 (session s12)", out)
        self.assertIn("Merged: DRY-13", out)
        self.assertIn("DRY-14", out.split("Still ready")[1])
        state = self.state()
        self.assertIsNone(state["train"])
        self.assertEqual([e["item"] for e in state["ready"]], ["DRY-14"])
        # The usual checks of finish-item and archive-session agree.
        git(self.repo, "merge-base", "--is-ancestor", "dry-12-work", "origin/develop")
        git(self.repo, "worktree", "remove", a)
        git(self.repo, "branch", "-u", "origin/develop", "dry-12-work")
        git(self.repo, "branch", "-d", "dry-12-work")
        self.assertIn("DRY-12 is merged", self.ok(self.repo, "status", "DRY-12"))

    def test_ready_refuses_unfinished_branches(self):
        tree = self.item(12)
        write(tree, "new.txt", "x")
        self.assertIn("not committed", self.refused(tree, "ready"))
        os.remove(os.path.join(tree, "new.txt"))
        self.assertIn("DRY-13", self.refused(tree, "ready", "DRY-13"))
        self.assertIn("item branch", self.refused(self.repo, "ready"))
        # The integration branch moved on.
        write(self.repo, "other.txt", "x")
        git(self.repo, "add", "-A")
        git(self.repo, "commit", "-qm", "[DRY-2] Other")
        git(self.repo, "push", "-q", "origin", "develop")
        self.assertIn("rebase", self.refused(tree, "ready").lower())
        git(tree, "rebase", "-q", "origin/develop")
        self.ok(tree, "ready")
        empty = os.path.join(self.base, "repo-15")
        git(self.repo, "worktree", "add", "-q", "-b", "dry-15-x", empty, "origin/develop")
        self.assertIn("nothing to merge", self.refused(empty, "ready"))
        self.assertEqual([e["item"] for e in self.state()["ready"]], ["DRY-12"])

    def test_documentation_goes_in_by_itself(self):
        tree = self.item(12, files={"docs/a.md": "x\n"})
        self.assertIn("merge-branch", self.refused(tree, "ready"))

    def test_later_commits_are_not_taken_along(self):
        tree = self.item(12)
        self.ok(tree, "ready")
        write(tree, "late.txt", "x")
        git(tree, "add", "-A")
        git(tree, "commit", "-qm", "[DRY-12] Late")
        out = self.ok(self.repo, "start")
        self.assertIn("DRY-12 has new commits", out)
        self.assertIn("No branch is ready", out)
        self.assertIsNone(self.state()["train"])
        self.ok(tree, "ready")
        self.assertIn(git(tree, "rev-parse", "HEAD"), self.ok(self.repo, "start"))

    def test_a_branch_that_is_left_out(self):
        a, b = self.item(12), self.item(13)
        self.ok(a, "ready")
        self.ok(b, "ready", "--session", "s13")
        self.ok(self.repo, "start")
        self.assertIn("session s13", self.ok(self.repo, "out", "DRY-13", "--why", "test_wash fails"))
        self.drive(12)
        self.ok(self.repo, "end")
        self.assertIn("DRY-13 was left out", self.ok(self.repo, "status"))
        self.assertIn("test_wash fails", self.ok(self.repo, "status", "DRY-13"))
        git(b, "rebase", "-q", "origin/develop")
        self.ok(b, "ready")
        self.assertEqual(self.state()["out"], {})

    def test_conflict_and_a_push_that_is_refused(self):
        """The Git commands of the merge-train skill, step by step."""
        a = self.item(12, files={"shared.txt": "from a\n"})
        b = self.item(13, files={"shared.txt": "from b\n"})
        c = self.item(14)
        for tree in (a, b, c):
            self.ok(tree, "ready")
        self.ok(self.repo, "start")
        train = os.path.join(self.base, "repo-train")
        git(self.repo, "worktree", "add", "-q", "--detach", train, "origin/develop")

        def stack():
            git(train, "reset", "-q", "--hard")
            git(train, "clean", "-fdq")
            git(train, "checkout", "-q", "--detach", "origin/develop")
            for entry in self.state()["train"]["stack"]:
                try:
                    git(train, "merge", "--no-ff", "-m", "[%(item)s] Merge %(branch)s" % entry, entry["commit"])
                except AssertionError:
                    git(train, "merge", "--abort")
                    self.ok(train, "out", entry["item"], "--why", "conflict in shared.txt")

        stack()
        self.assertEqual([e["item"] for e in self.state()["train"]["stack"]], ["DRY-12", "DRY-14"])
        # Documentation lands while the train tests.
        write(self.repo, "note.md", "x\n")
        git(self.repo, "add", "-A")
        git(self.repo, "commit", "-qm", "[DRY-3] Note")
        git(self.repo, "push", "-q", "origin", "develop")
        with self.assertRaises(AssertionError):
            git(train, "push", "origin", "HEAD:develop")
        self.assertEqual(git(train, "diff", "--name-only", "--no-renames", "HEAD...origin/develop"), "note.md")
        stack()
        git(train, "push", "-q", "origin", "HEAD:develop")
        out = self.ok(train, "end")
        self.assertIn("Merged: DRY-12", out)
        self.assertIn("Merged: DRY-14", out)
        self.assertIn("conflict in shared.txt", self.ok(b, "status", "DRY-13"))
        self.assertIn("rebase", self.refused(b, "ready").lower())
        self.assertEqual(git(train, "status", "--porcelain"), "")

    def test_crash_after_the_push(self):
        a, b = self.item(12), self.item(13)
        self.ok(a, "ready")
        self.ok(b, "ready")
        self.ok(self.repo, "start", "--session", "gone")
        self.drive(12)
        # The driver died before `end`. The next one knows from Git what is in.
        self.assertIn("--take-over", self.refused(self.repo, "start"))
        out = self.ok(self.repo, "start", "--take-over", "--session", "new")
        self.assertIn("Merged: DRY-12", out)
        self.assertEqual([e["item"] for e in self.state()["train"]["stack"]], ["DRY-13"])

    def test_pause(self):
        a, b = self.item(12), self.item(13)
        self.ok(a, "ready")
        self.ok(b, "ready")
        pause_state.pause(self.repo, item="DRY-12")
        out = self.ok(self.repo, "start")
        self.assertIn("DRY-12 is paused", out)
        self.assertEqual([e["item"] for e in self.state()["train"]["stack"]], ["DRY-13"])
        self.ok(self.repo, "end")
        pause_state.pause(self.repo, reason="lunch")
        self.assertIn("paused", self.refused(self.repo, "start"))
        self.assertEqual([e["item"] for e in self.state()["ready"]], ["DRY-12", "DRY-13"])
        self.assertIsNotNone(check("git worktree add --detach ../repo-train origin/develop", "DRY",
                                   pause_reason=lambda _folder, branch: pause_state.item_pause_reason(self.repo, branch)))

    def test_withdraw_and_branches_that_are_gone(self):
        a, b = self.item(12), self.item(13)
        self.ok(a, "ready")
        self.ok(b, "ready")
        self.ok(a, "withdraw")
        git(self.repo, "worktree", "remove", b)
        git(self.repo, "branch", "-D", "dry-13-work")
        self.assertIn("No branch is ready", self.ok(self.repo, "start"))
        self.assertEqual(self.state()["ready"], [])

    def test_off_by_default(self):
        write(self.repo, "AGENTS.md", AGENTS.replace("- Merge train: on\n", ""))
        self.assertIn("Merge train", self.refused(self.repo, "start"))
        self.assertIn("off", self.ok(self.repo, "status"))
        self.assertFalse(os.path.exists(os.path.join(self.repo, ".git", "dean-agent-workflow", "train.json")))

    def test_the_driver_may_use_its_commands(self):
        for command in ("git worktree add --detach ../repo-train origin/develop",
                        "git checkout --detach origin/develop",
                        'git merge --no-ff -m "[DRY-12] Merge dry-12-work" abc123',
                        "git merge --abort", "git push origin HEAD:develop", "git reset --hard HEAD~1", "git clean -fd"):
            with self.subTest(command=command):
                self.assertIsNone(check(command, "DRY", integration_for="develop"))


if __name__ == "__main__":
    unittest.main()
