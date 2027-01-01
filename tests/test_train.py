"""Tests for the merge train's state, on real repositories.

Run: python -m unittest discover -s tests
"""

import contextlib
import io
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from unittest import mock

HOOKS = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "hooks")
sys.path.insert(0, HOOKS)

import pause_state  # noqa: E402
import train_state  # noqa: E402
import workflow_settings  # noqa: E402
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
        """Run the tool, naming the train and the tested commit unless the test does."""
        args = list(args)
        if args[0] in ("push", "out", "end") and "--train" not in args:
            train = json.loads(subprocess.run([sys.executable, TOOL, "--cwd", folder, "status", "--json"],
                                              capture_output=True, text=True, encoding="utf-8").stdout)["train"]
            args += ["--train", train["id"]] if train else []
        if args[0] == "push" and "--tested" not in args:
            args += ["--tested", args[1]]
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

    def stack(self, *numbers):
        """Merge the listed branches in the train's worktree, as the skill says."""
        train = os.path.join(self.base, "repo-train")
        if not os.path.isdir(train):
            git(self.repo, "worktree", "add", "-q", "--detach", train, "origin/develop")
        git(train, "reset", "-q", "--hard")
        git(train, "clean", "-fdq")
        git(train, "checkout", "-q", "--detach", "origin/develop")
        for entry in self.state()["train"]["stack"]:
            if not numbers or entry["item"] in ["DRY-%d" % n for n in numbers]:
                git(train, "merge", "-q", "--no-ff", "-m", "[%(item)s] Merge %(branch)s" % entry, entry["commit"])
        return git(train, "rev-parse", "HEAD")

    def land(self, name, text="x\n"):
        """Somebody else pushes a commit to develop."""
        write(self.repo, name, text)
        git(self.repo, "pull", "-q", "--ff-only")
        git(self.repo, "add", "-A")
        git(self.repo, "commit", "-qm", "[DRY-3] Land " + name)
        git(self.repo, "push", "-q", "origin", "develop")

    def in_develop(self, tree):
        git(self.repo, "fetch", "-q")
        return subprocess.run(["git", "-C", self.repo, "merge-base", "--is-ancestor", git(tree, "rev-parse", "HEAD"),
                               "origin/develop"]).returncode == 0

    def test_ready_start_push_end(self):
        a, b = self.item(12), self.item(13)
        self.assertIn("DRY-12 is ready", self.ok(a, "ready", "--session", "s12"))
        self.ok(b, "ready", "DRY-13")
        self.assertIn("A train can start with DRY-12, DRY-13", self.ok(self.repo, "status"))
        out = self.ok(self.repo, "start", "--session", "s1")
        self.assertIn(git(a, "rev-parse", "HEAD"), out)
        self.assertLess(out.index("DRY-12"), out.index("DRY-13"))
        self.assertIn("s1", self.refused(self.repo, "start", "--session", "s2"))
        c = self.item(14)
        out = self.ok(c, "ready")
        self.assertIn("train is running", out)
        self.assertIn("s1", out)
        tested = self.stack(12, 13)
        self.assertIn("Pushed", self.ok(self.repo, "push", tested))
        self.assertTrue(self.in_develop(a) and self.in_develop(b))
        out = self.ok(self.repo, "end")
        self.assertIn("Merged: DRY-12 (session s12)", out)
        self.assertIn("Merged: DRY-13", out)
        self.assertIn("DRY-14", out.split("A train can start")[1])
        state = self.state()
        self.assertIsNone(state["train"])
        self.assertEqual([e["item"] for e in state["ready"]], ["DRY-14"])
        # The usual checks of finish-item and archive-session agree.
        git(self.repo, "worktree", "remove", a)
        git(self.repo, "branch", "-u", "origin/develop", "dry-12-work")
        git(self.repo, "branch", "-d", "dry-12-work")
        self.assertIn("DRY-12 is merged", self.ok(self.repo, "status", "DRY-12"))

    def test_push_refuses_what_must_not_go_in(self):
        a, b = self.item(12), self.item(13)
        for tree in (a, b):
            self.ok(tree, "ready")
        self.assertIn("start", self.refused(self.repo, "push", git(a, "rev-parse", "HEAD"), "--train", "none"))
        self.ok(self.repo, "start")
        tested = self.stack()
        self.assertIn("stack again", self.ok(a, "withdraw"))
        self.assertIn("DRY-12", self.refused(self.repo, "push", tested))
        self.assertNotIn(git(a, "rev-parse", "HEAD"), self.ok(self.repo, "status"))
        pause_state.pause(self.repo, item="DRY-13")
        self.assertIn("paused", self.refused(self.repo, "push", self.stack(13)))
        pause_state.resume(self.repo, item="DRY-13")
        pause_state.pause(self.repo, reason="lunch")
        self.assertIn("paused", self.refused(self.repo, "push", self.stack(13)))
        self.assertIn("paused", self.ok(self.repo, "status"))
        pause_state.resume(self.repo)
        self.assertIn("none of the branches", self.refused(self.repo, "push", git(self.repo, "rev-parse", "origin/develop")))
        self.assertIn("not a commit", self.refused(self.repo, "push", "nonsense"))
        self.assertFalse(self.in_develop(a) or self.in_develop(b))
        self.ok(self.repo, "push", self.stack(13))
        self.assertTrue(self.in_develop(b) and not self.in_develop(a))

    def test_documentation_lands_during_the_test(self):
        a, b = self.item(12, files={"a.txt": "x\n", "README.md": "from a\n"}), self.item(13)
        for tree in (a, b):
            self.ok(tree, "ready")
        self.ok(self.repo, "start")
        tested = self.stack()
        self.land("note.md")
        git(self.repo, "update-ref", "refs/remotes/origin/develop", "HEAD~1")  # not fetched yet
        moved = self.run_tool(self.repo, "push", tested)
        self.assertEqual(moved.returncode, 3)
        self.assertIn("--tested %s" % tested, moved.stderr)
        self.ok(self.repo, "push", self.stack(), "--tested", tested)
        self.assertTrue(self.in_develop(a) and self.in_develop(b))

    def test_an_old_test_run_counts_only_for_the_same_stack(self):
        a, b = self.item(12, files={"a.txt": "x\n", "README.md": "from a\n"}), self.item(13)
        for tree in (a, b):
            self.ok(tree, "ready")
        self.ok(self.repo, "start")
        tested = self.stack()
        self.land("README.md", "from somebody else\n")
        self.assertEqual(self.run_tool(self.repo, "push", tested).returncode, 3)
        self.ok(self.repo, "out", "DRY-12", "--why", "conflict in README.md")
        alone = self.stack(13)
        error = self.refused(self.repo, "push", alone, "--tested", tested)
        self.assertIn("a.txt", error)
        self.assertIn("test", error.lower())
        self.ok(self.repo, "push", alone)

    def test_a_push_that_the_remote_refuses(self):
        self.ok(self.item(12), "ready")
        self.ok(self.repo, "start")
        hook = os.path.join(self.base, "origin.git", "hooks", "pre-receive")
        write(self.base, "origin.git/hooks/pre-receive", "#!/bin/sh\necho no merge commits here >&2\nexit 1\n")
        os.chmod(hook, 0o755)
        error = self.refused(self.repo, "push", self.stack())
        self.assertIn("no merge commits here", error)
        self.assertIn("owner", error)
        out = self.ok(self.repo, "end")
        self.assertNotIn("A train can start", out)
        self.assertIn("no merge commits here", self.refused(self.repo, "start"))
        self.ok(self.repo, "start", "--anyway")

    def test_overlaps_are_named(self):
        a = self.item(12, files={"shared.txt": "one\n\n\n\n\n\nend\n"})
        b = self.item(13, files={"notes.md": "b\n", "b.txt": "x\n"})
        c = self.item(14, files={"notes.md": "c\n", "b.txt": "x\n"})
        d = self.item(15, files={"d.txt": "x\n", "shared.txt": "one\ntwo\n"})
        for tree in (a, b, c):
            self.ok(tree, "ready")
        out = self.ok(self.repo, "start")
        self.assertIn("b.txt (DRY-13, DRY-14)", out)
        self.assertNotIn("notes.md", out)
        self.ok(self.repo, "out", "DRY-14", "--why", "conflict")
        self.ok(d, "ready")
        self.ok(self.repo, "push", self.stack(12, 13))
        self.ok(self.repo, "end")
        # An earlier train changed the same file.
        self.assertIn("shared.txt (DRY-15, origin/develop)", self.ok(self.repo, "start"))

    def test_ready_refuses_unfinished_branches(self):
        tree = self.item(12)
        write(tree, "new.txt", "x")
        self.assertIn("not committed", self.refused(tree, "ready"))
        os.remove(os.path.join(tree, "new.txt"))
        self.assertIn("DRY-13", self.refused(tree, "ready", "DRY-13"))
        self.assertIn("integration branch", self.refused(self.repo, "ready", "DRY-12"))
        other = os.path.join(self.base, "tool-tree")
        git(self.repo, "worktree", "add", "-q", "-b", "claude/quick-fox", other, "origin/develop")
        write(other, "fox.txt", "x")
        git(other, "add", "-A")
        git(other, "commit", "-qm", "[DRY-16] Fox")
        self.assertIn("ready DRY-16", self.refused(other, "ready"))
        self.ok(other, "ready", "DRY-16")
        self.ok(other, "withdraw", "DRY-16")
        self.refused(other, "withdraw")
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
        self.assertIn("no train was started", out)
        self.assertIsNone(self.state()["train"])
        self.assertNotIn("A train can start", self.ok(self.repo, "status"))
        self.ok(tree, "ready")
        self.assertIn(git(tree, "rev-parse", "HEAD"), self.ok(self.repo, "start"))
        tested = self.stack()
        write(tree, "later.txt", "x")
        git(tree, "add", "-A")
        git(tree, "commit", "-qm", "[DRY-12] Later")
        self.ok(self.repo, "push", tested)
        self.assertIn("newer commits", self.ok(self.repo, "end"))
        self.assertIn("newer commits", self.ok(self.repo, "status", "DRY-12"))

    def test_a_branch_that_is_left_out(self):
        a, b = self.item(12), self.item(13)
        self.ok(a, "ready")
        self.ok(b, "ready", "--session", "s13")
        self.ok(self.repo, "start")
        self.ok(self.repo, "out", "DRY-13", "--why", "test_wash fails")
        self.ok(self.repo, "push", self.stack(12))
        out = self.ok(self.repo, "end")
        self.assertIn("Left out: DRY-13 (session s13): test_wash fails", out)
        self.assertIn("DRY-13 was left out", self.ok(self.repo, "status"))
        self.assertIn("test_wash fails", self.ok(self.repo, "status", "DRY-13"))
        git(b, "rebase", "-q", "origin/develop")
        self.ok(b, "ready")
        self.assertEqual(self.state()["out"], {})
        # The same commit would only fail again.
        self.ok(self.repo, "start")
        self.ok(self.repo, "out", "DRY-13", "--why", "test_wash fails")
        self.ok(self.repo, "end")
        self.assertIn("test_wash fails", self.refused(b, "ready"))
        self.ok(b, "withdraw")
        self.ok(b, "ready")

    def test_crash_after_the_push(self):
        a, b = self.item(12), self.item(13)
        self.ok(a, "ready")
        self.ok(b, "ready")
        self.ok(self.repo, "start", "--session", "gone")
        self.ok(self.repo, "push", self.stack(12))
        # The driver died before `end`. The next one knows from Git what is in.
        old = self.state()["train"]["id"]
        self.assertIn("--take-over " + old, self.refused(self.repo, "start"))
        out = self.ok(self.repo, "start", "--take-over", old, "--session", "new")
        self.assertIn("Merged: DRY-12", out)
        self.assertEqual([e["item"] for e in self.state()["train"]["stack"]], ["DRY-13"])
        self.assertIn("Merged: DRY-12", self.ok(self.repo, "end"))

    def test_only_one_chat_takes_over(self):
        a, b = self.item(12), self.item(13)
        self.ok(a, "ready")
        self.ok(b, "ready")
        self.ok(self.repo, "start")
        old = self.state()["train"]["id"]
        self.ok(self.repo, "start", "--take-over", old)
        tested, mine = self.stack(), self.state()["train"]["id"]
        self.assertIn(mine, self.refused(self.repo, "start", "--take-over", old))
        # The one that was replaced can't push or end anything any more.
        self.assertIn("another chat", self.refused(self.repo, "push", tested, "--train", old))
        self.assertIn("another chat", self.refused(self.repo, "end", "--train", old))
        self.ok(self.repo, "push", tested, "--train", mine)

    def test_a_dead_train_is_told_once_while_paused(self):
        a, b = self.item(12), self.item(13)
        self.ok(a, "ready")
        self.ok(b, "ready")
        self.ok(self.repo, "start")
        self.ok(self.repo, "push", self.stack(12))
        old = self.state()["train"]["id"]
        pause_state.pause(self.repo)
        done = self.run_tool(self.repo, "start", "--take-over", old)
        self.assertEqual(done.returncode, 1)
        self.assertIn("Merged: DRY-12", done.stdout)
        self.assertIsNone(self.state()["train"])
        self.assertNotIn("Merged: DRY-12.", self.run_tool(self.repo, "start").stdout)

    def test_two_fixes_go_in_together(self):
        a, b, c = self.item(12), self.item(20), self.item(21)
        for tree in (a, b):
            self.ok(tree, "ready")
        self.ok(self.repo, "start")
        self.ok(self.repo, "end", "--blocked-by", "DRY-20")
        self.ok(self.repo, "start")
        self.ok(self.repo, "end", "--blocked-by", "DRY-21")
        # One of them alone would be red again.
        error = self.refused(self.repo, "start")
        self.assertIn("DRY-20 and DRY-21 are merged", error)
        self.assertIn("--anyway", error)
        self.ok(c, "ready")
        self.ok(self.repo, "start")
        self.assertEqual([e["item"] for e in self.state()["train"]["stack"]], ["DRY-20", "DRY-21"])
        self.ok(self.repo, "push", self.stack())
        self.assertIn("A train can start with DRY-12", self.ok(self.repo, "end"))

    def test_ready_again_replaces_what_the_train_holds(self):
        tree = self.item(12)
        self.ok(tree, "ready")
        self.ok(self.repo, "start")
        tested = self.stack()
        write(tree, "file12.txt", "fixed\n")
        git(tree, "commit", "-qa", "--amend", "-m", "[DRY-12] Fixed")
        self.assertIn("stack again", self.ok(tree, "ready"))
        self.assertIn("DRY-12", self.refused(self.repo, "push", tested))

    def test_a_branch_on_top_of_one_that_was_left_out(self):
        a = self.item(13)
        b = os.path.join(self.base, "repo-14")
        git(self.repo, "worktree", "add", "-q", "-b", "dry-14-top", b, "dry-13-work")
        write(b, "top.txt", "x")
        git(b, "add", "-A")
        git(b, "commit", "-qm", "[DRY-14] Top")
        for tree in (a, b):
            self.ok(tree, "ready")
        self.ok(self.repo, "start")
        self.ok(self.repo, "out", "DRY-13", "--why", "broken")
        self.assertIn("DRY-14 is built on it", self.refused(self.repo, "push", self.stack(14)))
        out = self.ok(self.repo, "end")
        self.assertIn("DRY-14 is built on DRY-13", out)
        self.assertNotIn("A train can start", out)

    def test_a_left_out_branch_that_got_in_another_way(self):
        a, b = self.item(12), self.item(20)
        self.ok(b, "ready")
        self.ok(self.repo, "start")
        self.ok(self.repo, "out", "DRY-20", "--why", "not enough")
        self.ok(self.repo, "end")
        git(b, "push", "-q", "origin", "HEAD:develop")
        git(a, "rebase", "-q", "origin/develop")
        self.ok(a, "ready")
        self.assertIn("A train can start with DRY-12", self.ok(self.repo, "status"))
        self.ok(self.repo, "start")
        self.assertEqual(self.state()["out"], {})

    def test_ready_twice_changes_nothing(self):
        a = self.item(12)
        self.ok(a, "ready")
        self.ok(self.repo, "start")
        tested = self.stack()
        self.assertIn("already ready", self.ok(a, "ready"))
        write(a, "more.txt", "x")
        git(a, "add", "-A")
        git(a, "commit", "-qm", "[DRY-12] More")
        self.ok(a, "ready")
        # The old commit failed, not the new one.
        self.assertIn("newer commit", self.refused(self.repo, "out", "DRY-12", "--why", "failed"))
        self.refused(self.repo, "push", tested)
        self.assertEqual([e["item"] for e in self.state()["ready"]], ["DRY-12"])

    def test_a_slow_push_does_not_lose_a_branch(self):
        """ready must work while the train pushes, and must not be overwritten."""
        a, b = self.item(12), self.item(13)
        self.ok(a, "ready")
        self.ok(self.repo, "start")
        hook = os.path.join(self.base, "origin.git", "hooks", "pre-receive")
        write(self.base, "origin.git/hooks/pre-receive", "#!/bin/sh\nsleep 3\n")
        os.chmod(hook, 0o755)
        tested, train = self.stack(), self.state()["train"]["id"]
        slow = subprocess.Popen([sys.executable, TOOL, "--cwd", self.repo, "push", tested, "--tested", tested, "--train", train],
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        time.sleep(1.5)
        start = time.time()
        self.ok(b, "ready")
        self.assertLess(time.time() - start, 1.4)
        self.assertIn("too late", self.ok(a, "withdraw"))
        slow.communicate()
        self.assertEqual(slow.returncode, 0)
        self.assertEqual([e["item"] for e in self.state()["ready"]], ["DRY-13"])
        self.assertIn("Merged: DRY-12", self.ok(self.repo, "end"))

    def test_without_a_connection(self):
        self.ok(self.item(12), "ready")
        self.ok(self.repo, "start")
        tested = self.stack()
        os.rename(os.path.join(self.base, "origin.git"), os.path.join(self.base, "away.git"))
        self.assertIn("reach", self.refused(self.repo, "push", tested))
        self.assertIn("reach", self.refused(self.repo, "start", "--take-over", self.state()["train"]["id"]))
        os.rename(os.path.join(self.base, "away.git"), os.path.join(self.base, "origin.git"))
        self.ok(self.repo, "push", tested)
        os.rename(os.path.join(self.base, "origin.git"), os.path.join(self.base, "away.git"))
        self.assertIn("reach", self.ok(self.repo, "end"))
        self.assertIsNone(self.state()["train"])

    def test_output_that_nobody_reads(self):
        self.ok(self.item(12), "ready")
        subprocess.run('"%s" "%s" --cwd "%s" start | true' % (sys.executable, TOOL, self.repo), shell=True,
                       stderr=subprocess.DEVNULL)
        self.assertIsNotNone(self.state()["train"])

    def test_the_integration_branch_itself_is_red(self):
        a, b = self.item(12), self.item(20)
        self.ok(a, "ready")
        self.ok(self.repo, "start")
        self.assertIn("DRY-20", self.ok(self.repo, "end", "--blocked-by", "DRY-20"))
        self.assertIn("DRY-20", self.refused(self.repo, "start"))
        out = self.ok(self.repo, "status")
        self.assertIn("until DRY-20 is merged", out)
        self.assertNotIn("A train can start", out)
        self.ok(b, "ready")
        self.assertIn("A train can start with DRY-20", self.ok(self.repo, "status"))
        self.ok(self.repo, "start")
        self.assertEqual([e["item"] for e in self.state()["train"]["stack"]], ["DRY-20"])
        self.ok(self.repo, "push", self.stack())
        self.assertIn("A train can start with DRY-12", self.ok(self.repo, "end"))
        self.ok(self.repo, "end", "--blocked-by", "DRY-21")
        self.assertIn("DRY-12", self.ok(self.repo, "start", "--anyway"))

    def test_a_state_file_that_is_in_use_is_not_taken_for_empty(self):
        """A virus scanner or a backup can hold a file for a moment on Windows."""
        for number in (12, 13):
            self.ok(self.item(number), "ready")
        late = self.item(14)
        pause_state.pause(self.repo, item="DRY-12")
        real = open

        def in_use(path, mode="r", *args, **kwargs):
            if os.path.basename(str(path)) in held and "r" in mode:
                raise PermissionError(13, "in use")
            return real(path, mode, *args, **kwargs)
        for held, tool, args in ((["train.json"], train_state, ["ready"]), (["pause.json"], train_state, ["start"]),
                                 (["pause.json"], pause_state, ["pause", "--item", "DRY-13"]),
                                 (["AGENTS.md"], train_state, ["ready"]), ([".git"], train_state, ["ready"]),
                                 ([".git"], pause_state, ["status"])):
            with self.subTest(held=held, args=args), mock.patch("builtins.open", in_use), \
                    mock.patch.object(workflow_settings, "PATIENCE", 0.2), \
                    contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()) as said:
                self.assertEqual(tool.main(["--cwd", late] + args), 1)
                self.assertIn("in use", said.getvalue())
        self.assertEqual([e["item"] for e in self.state()["ready"]], ["DRY-12", "DRY-13"])
        self.assertEqual(list(pause_state.load(self.repo)["items"]), ["DRY-12"])
        # Only for a moment: then it goes on as if nothing had happened.
        failures = []

        def once(path, mode="r", *args, **kwargs):
            if str(path).endswith("train.json") and "r" in mode and len(failures) < 3:
                failures.append(path)
                raise PermissionError(13, "in use")
            return real(path, mode, *args, **kwargs)
        with mock.patch("builtins.open", once), contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(train_state.main(["--cwd", late, "ready"]), 0)
        self.assertEqual(len(self.state()["ready"]), 3)

    def in_process(self, tool, *args, held=lambda path, mode: False, replace=os.replace):
        """Run a tool here, with files that are in use. Return (exit code, output)."""
        real = open

        def fake(path, mode="r", *more, **kwargs):
            if isinstance(path, str) and held(path, mode):
                raise PermissionError(13, "in use")
            return real(path, mode, *more, **kwargs)
        said = io.StringIO()
        with mock.patch("builtins.open", fake), mock.patch("os.replace", replace), \
                mock.patch.object(workflow_settings, "PATIENCE", 0.2), \
                contextlib.redirect_stdout(said), contextlib.redirect_stderr(said):
            code = tool.main(["--cwd"] + list(args))
        return code, said.getvalue()

    def test_settings_that_are_in_use_never_send_a_push_to_main(self):
        git(self.repo, "push", "-q", "origin", "develop:main")
        tree = self.item(12)
        self.ok(tree, "ready")
        self.ok(self.repo, "start")
        stack, before = self.stack(), git(self.repo, "ls-remote", "origin")
        push = [train_state, self.repo, "push", stack, "--tested", stack, "--train", self.state()["train"]["id"]]
        code, said = self.in_process(*push, held=lambda path, mode: path.endswith("AGENTS.md"))
        self.assertEqual((code, git(self.repo, "ls-remote", "origin")), (1, before), said)
        # The same with an old AGENTS.md that names no integration branch, or has no train.
        for line in ("- Integration branch: `develop`\n", "- Merge train: on\n"):
            write(self.repo, "AGENTS.md", AGENTS.replace(line, ""))
            code, said = self.in_process(*push)
            self.assertEqual((code, git(self.repo, "ls-remote", "origin")), (1, before), said)
        write(self.repo, "AGENTS.md", AGENTS)
        self.assertEqual(self.in_process(*push)[0], 0)
        self.assertTrue(self.in_develop(tree))

    def test_a_push_that_worked_is_never_called_undone(self):
        tree = self.item(12)
        self.ok(tree, "ready")
        self.ok(self.repo, "start")
        stack, train = self.stack(), self.state()["train"]["id"]
        code, said = self.in_process(
            train_state, self.repo, "push", stack, "--tested", stack, "--train", train,
            held=lambda path, mode: path.endswith("train.json") and "r" in mode and self.in_develop(tree))
        self.assertEqual(code, 0, said)
        self.assertIn("Pushed", said)
        self.assertNotIn("Nothing was changed", said)
        self.assertIn("Merged: DRY-12", self.ok(self.repo, "end"))

    def test_a_state_that_cannot_be_saved(self):
        tree, tries = self.item(12), []

        def busy(source, target):
            tries.append(target)
            raise PermissionError(13, "Access is denied")
        for tool, args in ((train_state, ["ready"]), (pause_state, ["pause"])):
            code, said = self.in_process(tool, tree, *args, replace=busy)
            self.assertEqual(code, 1, said)
            self.assertIn("Access is denied", said)
        self.assertGreater(len(tries), 2)
        self.assertEqual(self.state()["ready"], [])
        # It must not say that something happened that was never saved.
        self.ok(tree, "ready")
        for args, claim in ((["withdraw", "DRY-12"], "not ready any more"), (["start"], "You drive")):
            code, said = self.in_process(train_state, tree, *args, replace=busy)
            self.assertEqual(code, 1)
            self.assertNotIn(claim, said)

    def test_a_refused_push_is_explained_even_if_the_list_is_in_use(self):
        tree = self.item(12)
        self.ok(tree, "ready")
        self.ok(self.repo, "start")
        stack, train = self.stack(), self.state()["train"]["id"]
        hooks = os.path.join(self.base, "origin.git", "hooks")
        write(hooks, "pre-receive", "#!/bin/sh\necho merge commits are not allowed\ntouch refused\nexit 1\n")
        os.chmod(os.path.join(hooks, "pre-receive"), 0o755)
        since = []

        def after_the_push(path, mode):
            if not path.endswith("train.json") or "r" not in mode \
                    or not os.path.exists(os.path.join(self.base, "origin.git", "refused")):
                return False
            since.append(time.time())
            return time.time() - since[0] < 0.25
        code, said = self.in_process(train_state, self.repo, "push", stack, "--tested", stack, "--train", train,
                                     held=after_the_push)
        self.assertEqual(code, 1)
        self.assertGreater(len(since), 1)
        self.assertIn("merge commits are not allowed", said)
        self.assertIn("merge commits", self.refused(self.repo, "start", "--take-over", train))

    def test_the_guard_refuses_while_it_cannot_tell(self):
        """An unreadable pause state must not let the rest of the command through."""
        import guard_git
        pause_state.pause(self.repo, item="DRY-13")
        for command in ("git worktree add ../w -b dry-13-x origin/develop",
                        "git worktree add ../w -b dry-12-x origin/develop && git stash"):
            event = io.BytesIO(json.dumps({"cwd": self.repo, "tool_input": {"command": command}}).encode())
            tool = mock.Mock(main=lambda _args: guard_git.run())
            with mock.patch.object(sys, "stdin", mock.Mock(buffer=event)):
                code, said = self.in_process(tool, self.repo, held=lambda path, mode: path.endswith("pause.json"))
            self.assertEqual(code, 2, said)

    def test_damaged_state(self):
        self.ok(self.item(12), "ready")
        path = os.path.join(self.repo, ".git", "dean-agent-workflow", "train.json")
        with open(path, "w", encoding="utf-8") as handle:
            handle.write("{broken")
        done = self.run_tool(self.repo, "start")
        self.assertEqual(done.returncode, 0)
        self.assertIn("train.json.broken", done.stderr)
        self.assertTrue(os.path.exists(path + ".broken"))
        with open(path, "w", encoding="utf-8") as handle:
            handle.write('{"ready": [{"item": "DRY-12"}, 3], "train": {"stack": [1]}, "out": {"x": 1}, "merged": [{}]}')
        self.assertIn("No train is running", self.ok(self.repo, "status"))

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

    def test_trains_run_while_the_project_finishes_up(self):
        self.ok(self.item(12), "ready")
        pause_state.pause(self.repo, mode="finish")
        self.ok(self.repo, "start")
        self.assertEqual([e["item"] for e in self.state()["train"]["stack"]], ["DRY-12"])

    def test_withdraw_and_branches_that_are_gone(self):
        a, b = self.item(12), self.item(13)
        self.ok(a, "ready")
        self.ok(b, "ready")
        self.ok(a, "withdraw")
        git(self.repo, "worktree", "remove", b)
        git(self.repo, "branch", "-D", "dry-13-work")
        self.assertIn("no train was started", self.ok(self.repo, "start"))
        self.assertEqual(self.state()["ready"], [])

    def test_off_by_default(self):
        write(self.repo, "AGENTS.md", AGENTS.replace("- Merge train: on\n", ""))
        self.assertIn("Merge train", self.refused(self.repo, "start"))
        self.assertIn("off", self.ok(self.repo, "status"))
        self.assertIn("Merge train", self.refused(self.repo, "ready", "DRY-1"))
        self.assertFalse(os.path.exists(os.path.join(self.repo, ".git", "dean-agent-workflow", "train.json")))

    def test_turned_off_while_a_train_runs(self):
        tree = self.item(12)
        self.ok(tree, "ready")
        self.ok(self.repo, "start")
        write(self.repo, "AGENTS.md", AGENTS.replace("- Merge train: on\n", ""))
        self.assertIn("DRY-12", self.ok(self.repo, "status"))
        self.ok(self.repo, "withdraw", "DRY-12")
        self.ok(self.repo, "end")
        self.assertIsNone(self.state()["train"])

    def test_the_git_hook_allows_every_command_of_the_skill(self):
        with open(os.path.join(os.path.dirname(HOOKS), "skills", "merge-train", "SKILL.md"), encoding="utf-8") as f:
            text = f.read()
        commands = [line.strip() for block in text.split("```")[1::2] for line in block.splitlines()
                    if line.strip().startswith("git ")]
        self.assertGreater(len(commands), 5)
        for command in commands:
            for old, new in (("<repo-folder>", "repo"), ("<integration>", "develop"), ("<branch>", "dry-12-x"), ("<commit>", "abc123")):
                command = command.replace(old, new)
            self.assertNotIn("<", command)
            for main_folder in (True, False):
                with self.subTest(command=command, main_folder=main_folder):
                    # -C names the train's worktree, whatever folder the shell is in.
                    self.assertIsNone(check(command, "DRY", integration_for="develop",
                                            in_main_folder=lambda folder: main_folder and not folder))
            if "worktree" not in command and "fetch" not in command:
                self.assertIn("git -C ../repo-train", command)


if __name__ == "__main__":
    unittest.main()
