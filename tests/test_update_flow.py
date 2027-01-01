"""Tests for updates that pause and resume the running chats.

Run: python -m unittest discover -s tests
"""

import contextlib
import hashlib
import io
import json
import os
import pathlib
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
import update_flow as flow  # noqa: E402

AGENTS = "## Workflow settings\n\n- Owner: Sam\n- Plane project: %s\n- Test command: t\n"
def git(folder, *args):
    subprocess.run(["git", "-C", folder, "-c", "user.name=t", "-c", "user.email=t@t"] + list(args), check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


NEW = {"from": "1.4.0", "to": "1.5.0"}


class Case(unittest.TestCase):
    def setUp(self):
        self.base = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.base, ignore_errors=True)
        self.config = os.path.join(self.base, "config")
        env = mock.patch.dict(os.environ, {"CLAUDE_CONFIG_DIR": self.config, "CLAUDE_CODE_HOST_SESSION_ID": "me"})
        env.start()
        self.addCleanup(env.stop)

    def write(self, text, *parts):
        path = os.path.join(self.base, *parts)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w", encoding="utf-8") as f:
            f.write(text)
        return path

    def project(self, name, key=None):
        root = os.path.join(self.base, name)
        os.makedirs(os.path.join(root, ".git"))
        if key:
            self.write(AGENTS % key, name, "AGENTS.md")
        return root

    def run_tool(self, *args, stdin=""):
        """Return (exit code, output, errors) of the command line."""
        out, err = io.StringIO(), io.StringIO()
        given = mock.Mock(buffer=io.BytesIO(stdin.encode()))
        with mock.patch("sys.stdin", given), contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            code = flow.main(list(args))
        return code, out.getvalue(), err.getvalue()


class PauseAndResumeTest(Case):
    def setUp(self):
        super().setUp()
        self.dry, self.wet, self.plain = self.project("dry", "DRY"), self.project("wet", "WET"), self.project("plain")
        self.chats = [
            {"id": "a", "title": "DRY-12: wash", "cwd": self.dry, "startedBy": "boss"},
            {"id": "b", "title": "WET-3", "cwd": self.wet},
            {"id": "c", "title": "a chat", "cwd": self.plain},
            {"id": "me", "title": "this one", "cwd": self.dry},
        ]
        patch = mock.patch.object(flow, "check", return_value=NEW)
        patch.start()
        self.addCleanup(patch.stop)

    def begin(self, chats=None, mode="now", **more):
        return flow.begin(self.chats if chats is None else chats, mode, "me", "Pause now", **(more or {"papercrane": True}))

    def states(self):
        return {c["id"]: c["state"] for c in flow.load()["run"]["chats"]}

    def ids(self, count=9, me="me"):
        return [c["id"] for c, _text in flow.next_chats(count, me)]

    def test_pauses_everything_and_resumes_it(self):
        run = self.begin()
        self.assertIn('"Pause now"', flow.stop_text(run))
        self.assertEqual(self.states(), {"a": "asked", "b": "asked", "c": "asked", "boss": "stopped"})
        self.assertIn("papercrane 1.5.0", pause_state.load(self.dry)["all"]["reason"])
        self.assertTrue(pause_state.load(self.wet)["all"])
        flow.stopped("a", "tests next")  # the title names the item
        flow.stopped("b", "all done", finished=True)
        self.assertEqual(pause_state.load(self.dry)["items"]["DRY-12"]["stopped"]["where"], "tests next")
        self.assertEqual([c["id"] for c in flow.wait(0)], ["c"])

        first = flow.next_chats(2, "me")
        # "b" has nothing left to do, and "c" never said where it stopped.
        self.assertEqual([c["id"] for c, _text in first], ["a", "c"])
        self.assertIn("where you stopped: tests next", first[0][1])
        self.assertIn('"Pause now"', first[0][1])
        self.assertEqual(pause_state.load(self.dry), {"all": None, "items": {}})
        self.assertIsNone(pause_state.load(self.wet)["all"])
        # A crash before the messages went out must not lose them.
        self.assertEqual(self.ids(2), ["a", "c"])
        with self.assertRaises(flow.Refused):
            flow.end()
        flow.mark("a", "resumed")
        flow.mark("c", "resumed")
        last = flow.next_chats(5, "me")
        self.assertEqual([c["id"] for c, _text in last], ["boss"])
        self.assertIn("On every wake", last[0][1])
        flow.mark("boss", "gone")
        flow.end()
        self.assertIsNone(flow.load()["run"])

    def test_the_chat_that_began_it_hears_of_it_from_another_one(self):
        self.begin([self.chats[2]])
        self.assertEqual(self.ids(me="the scheduled task"), ["c", "me"])
        self.assertEqual(self.ids(me="the scheduled task"), ["c", "me"])

    def test_more_chats_can_be_added(self):
        self.begin([self.chats[0]])
        run = flow.add(self.chats)
        self.assertEqual([c["id"] for c in run["chats"]], ["a", "boss", "b", "c"])
        self.assertTrue(pause_state.load(self.wet)["all"])
        flow.stopped("b", "done", finished=True)
        flow.add([self.chats[1], self.chats[3], {"id": "boss", "title": "runs DRY", "cwd": self.dry}])
        self.assertEqual(self.states(), {"a": "asked", "b": "asked", "c": "asked", "boss": "asked"})

    def test_a_coordinator_that_works_is_stopped_and_comes_last(self):
        self.begin([{"id": "boss", "title": "runs DRY", "cwd": self.dry}, self.chats[0],
                    dict(self.chats[1], startedBy="me")])
        self.assertEqual(self.states(), {"boss": "asked", "a": "asked", "b": "asked"})
        self.assertEqual(self.ids(), ["a", "b", "boss"])

    def test_what_the_owner_paused_stays_paused(self):
        pause_state.pause(self.wet, reason="holiday")
        self.begin()
        # The owner pauses the other project too while the update goes on.
        pause_state.pause(self.dry, reason="not today")
        self.assertEqual(self.ids(), ["c"])
        self.assertEqual(self.states(), {"a": "left", "b": "left", "c": "asked", "boss": "left"})
        flow.mark("c", "resumed")
        self.assertIn("%s stays paused: the owner paused it" % self.dry, flow.end())
        self.assertEqual(pause_state.load(self.dry)["all"]["reason"], "not today")
        self.assertEqual(pause_state.load(self.wet)["all"]["reason"], "holiday")

    def test_an_item_the_owner_paused_is_not_told_to_go_on(self):
        self.begin()
        pause_state.pause(self.dry, item="DRY-12")
        self.assertNotIn("a", self.ids())
        self.assertEqual(self.states()["a"], "left")

    def test_what_the_owner_resumed_is_not_paused_again(self):
        self.begin(mode="finish")
        pause_state.resume(self.dry)
        flow.set_mode("now")
        self.assertIsNone(pause_state.load(self.dry)["all"])
        self.assertFalse(pause_state.finishing(pause_state.load(self.wet)))

    def test_finishing_first_and_then_stopping_now(self):
        run = self.begin(mode="finish")
        self.assertTrue(pause_state.finishing(pause_state.load(self.dry)))
        self.assertIn("start nothing new", flow.stop_text(run))
        flow.stopped("a", "waits for the owner")
        run = flow.set_mode("now")
        self.assertFalse(pause_state.finishing(pause_state.load(self.dry)))
        self.assertIn("safe point", flow.stop_text(run))
        self.assertEqual([c["id"] for c in flow.waiting(run)], ["b", "c"])

    def test_a_worktree_that_is_gone_doesnt_stop_the_resume(self):
        git(self.base, "init", "-b", "main", "real")
        real, tree = os.path.join(self.base, "real"), os.path.join(self.base, "real-7")
        self.write(AGENTS % "REAL", "real", "AGENTS.md")
        git(real, "add", ".")
        git(real, "commit", "-m", "start")
        git(real, "worktree", "add", "-b", "real-7-x", tree)
        self.begin([{"id": "t", "title": "REAL-7", "cwd": tree}, self.chats[1]])
        self.assertTrue(pause_state.load(real)["all"])
        git(real, "worktree", "remove", "--force", tree)
        self.assertEqual(self.ids(), ["t", "b"])
        self.assertIsNone(pause_state.load(real)["all"])

    def test_a_project_that_cant_be_paused_doesnt_strand_the_others(self):
        real = pause_state.pause_for_update

        def pause(project, *more):
            if project == self.wet:
                raise RuntimeError("in use")
            return real(project, *more)
        with mock.patch.object(pause_state, "pause_for_update", side_effect=pause):
            run = self.begin()
        self.assertIn("in use", run["problems"][0])
        self.assertTrue(pause_state.load(self.dry)["all"])
        self.assertEqual(flow.set_mode("now")["problems"], [])  # tried again
        self.assertTrue(pause_state.load(self.wet)["all"])
        flow.end(anyway=True)
        self.assertIsNone(pause_state.load(self.dry)["all"])

    def test_a_pause_that_cant_be_lifted_keeps_the_update(self):
        self.begin()
        with mock.patch.object(pause_state, "resume_after_update", side_effect=RuntimeError("in use")):
            self.assertEqual(self.ids(), ["c"])
            self.assertEqual(self.states()["a"], "asked")
            for chat in ("a", "b", "c", "boss"):
                flow.mark(chat, "resumed")
            with self.assertRaises(flow.Refused):
                flow.end()
        flow.end()
        self.assertIsNone(pause_state.load(self.dry)["all"])

    def test_a_project_that_is_gone_doesnt_block_the_end(self):
        self.begin()
        shutil.rmtree(self.wet)
        self.assertEqual(self.ids(), ["a", "b", "c", "boss"])
        flow.end(anyway=True)
        self.assertIsNone(flow.load()["run"])

    def test_a_forgotten_update_is_told(self):
        self.begin()
        self.assertEqual(flow.offer(self.dry), "")
        state = flow.load()
        state["run"]["touched"] -= flow.STUCK + 1
        flow._save(flow.path(), state)
        self.assertIn("nothing has happened for a while", flow.offer(self.dry))
        self.assertEqual(flow.offer(self.plain), "")
        flow.touch()
        self.assertEqual(flow.offer(self.dry), "")

    def test_a_restart_needs_no_new_papercrane(self):
        with mock.patch.object(flow, "check", return_value=None):
            with self.assertRaises(flow.Refused):
                self.begin()
        with self.assertRaises(flow.Refused):
            self.begin(restart=False)
        # A new papercrane that the owner wasn't asked about is left alone.
        self.assertEqual(self.begin(restart=True)["why"], "a restart")
        self.assertEqual(flow.restarted(), "early")
        self.assertEqual(flow.install(), "")
        with self.assertRaises(flow.Refused):
            self.begin(restart=True)

    def test_command_line(self):
        code, out, _err = self.run_tool("begin", "--chats", "-", "--said", "yes", "--queue", stdin=json.dumps(
            [{"sessionId": "me", "cwd": self.dry}, {"sessionId": "a", "cwd": self.dry, "title": "DRY-12"}]))
        self.assertEqual(code, 0)
        self.assertIn('Send this to each chat that is "asked"', out)
        self.assertEqual(self.run_tool("wait", "--minutes", "0")[0], 3)
        self.assertEqual(self.run_tool("stopped", "--where", "x")[0], 1)  # the driver isn't on the list
        self.assertEqual(self.run_tool("stopped", "--where", "x", "--chat", "a")[0], 0)
        self.assertEqual(self.run_tool("wait", "--minutes", "0")[0], 0)
        self.assertIn("=== a", self.run_tool("next")[1])
        self.assertEqual(self.run_tool("end")[0], 1)
        self.assertEqual(self.run_tool("end", "--anyway")[0], 0)
        self.assertEqual(self.run_tool("status")[1], "No update is going on.\n")
        self.assertEqual(self.run_tool("begin", "--chats", "-", "--said", "yes", "--queue", stdin="{oops")[0], 1)

    def test_a_broken_state_file_is_an_empty_one(self):
        self.write("[oops", "config", "papercrane", "update.json")
        self.assertIsNone(flow.load()["run"])

    def test_restart(self):
        self.begin()
        for before, here, told in (("1 x", "1 x", "no"), ("1 x", "2 y", "yes"), ("", "2 y", "unknown"),
                                   ("1 x", "", "unknown")):
            with mock.patch.object(flow, "app_instance", return_value=before):
                flow.before_restart()
            with mock.patch.object(flow, "app_instance", return_value=here):
                self.assertEqual(flow.restarted(), told)


class PapercraneTest(Case):
    def setUp(self):
        super().setUp()
        self.repo = self.project("dry", "DRY")
        local = mock.patch.dict(os.environ, {"LOCALAPPDATA": os.path.join(self.base, "local")})
        local.start()
        self.addCleanup(local.stop)
        self.exe = self.write("1.4.0", "local", "papercrane", "bin", "papercrane.exe")
        self.source("1.5.0")
        self.queue(False)
        # These stand in for programs: a copy's version is the text in it.
        self.ran, self.broken = [], ()
        for name, stand_in in (("papercrane_version", lambda exe: flow._read(exe) if os.path.exists(exe) else None),
                               ("call", self.call), ("install_program", self.install_program)):
            patch = mock.patch.object(flow, name, side_effect=stand_in)
            patch.start()
            self.addCleanup(patch.stop)
        which = mock.patch.object(flow.shutil, "which", return_value="go")
        which.start()
        self.addCleanup(which.stop)

    def source(self, version):
        self.write('const Version = "%s"\n' % version, "config", "plugins", "marketplaces", "papercrane",
                   "internal", "server", "http.go")

    def queue(self, paused):
        self.write(json.dumps({"paused": paused}), "local", "papercrane", "config.json")

    def call(self, args, **_more):
        self.ran.append(args[1])
        if args[1] == "build":
            self.write("1.5.0", args[args.index("-o") + 1])
        if args[1] == "resume":
            self.queue(False)
        return ""

    def install_program(self, exe):
        version = flow._read(exe)
        self.ran.append("install " + version)
        if version in self.broken:
            self.queue(True)  # as an install that is cut off leaves it
            with contextlib.suppress(FileNotFoundError):
                os.remove(self.exe)
            raise flow.Refused("cut off")
        shutil.copy(exe, self.exe)

    def begin(self):
        flow.begin([], said="yes", papercrane=True)

    def test_offers_until_someone_asks(self):
        text = flow.offer(self.repo)
        self.assertIn("papercrane 1.5.0 is ready (installed: 1.4.0)", text)
        self.assertEqual(flow.offer(self.project("plain")), "")
        self.assertTrue(flow.answer("asked"))
        self.assertFalse(flow.answer("asked"))
        self.assertEqual(flow.offer(self.repo), "")
        flow.answer("later")
        self.assertEqual(flow.offer(self.repo), "")
        self.assertTrue(flow.answer("asked"))  # the owner brought it up after all
        flow.answer("skip")
        self.assertEqual(flow.offer(self.repo), "")
        self.source("1.6.0")
        self.assertIn("papercrane 1.6.0", flow.offer(self.repo))
        self.source("1.3.0")
        self.assertEqual(flow.offer(self.repo), "")

    def test_no_papercrane_or_no_source(self):
        shutil.rmtree(flow.source())
        self.assertIsNone(flow.check())
        self.source("1.5.0")
        shutil.rmtree(os.path.join(self.base, "local"))
        with mock.patch.object(flow.shutil, "which", return_value=None):
            self.assertIsNone(flow.check())

    def test_installs(self):
        self.begin()
        self.assertEqual(flow.install(), "")
        self.assertEqual(flow._read(self.exe), "1.5.0")
        self.assertEqual(self.ran, ["build", "install 1.5.0", "status"])
        self.assertTrue(flow.load()["run"]["installed"])

    def release(self, text, checksum=None):
        """Put a ready-made program where the Releases page would be."""
        self.write(text, "releases", "v1.5.0", "papercrane.exe")
        self.write((checksum or hashlib.sha256(text.encode()).hexdigest()) + "  papercrane.exe\n",
                   "releases", "v1.5.0", "papercrane.exe.sha256")

    def without_go(self):
        url = pathlib.Path(self.base, "releases").as_uri()
        for patch in (mock.patch.object(flow.shutil, "which", return_value=None),
                      mock.patch.dict(os.environ, {"PAPERCRANE_RELEASES": url})):
            patch.start()
            self.addCleanup(patch.stop)

    def test_downloads_without_go(self):
        self.without_go()
        self.release("1.5.0")
        self.begin()
        self.assertEqual(flow.install(), "")
        self.assertEqual(flow._read(self.exe), "1.5.0")
        self.assertEqual(self.ran, ["install 1.5.0", "status"])

    def test_a_download_that_is_wrong_or_missing(self):
        self.without_go()
        self.begin()
        self.assertIn("could not be downloaded", flow.install())
        self.release("1.5.0", checksum="0" * 64)
        self.assertIn("doesn't match its checksum", flow.install())
        self.assertEqual(flow._read(self.exe), "1.4.0")
        self.assertEqual(self.ran, [])

    def test_a_newer_source_since_the_question(self):
        self.begin()
        self.source("1.6.0")
        self.assertIn("The new papercrane says it is 1.5.0, not 1.6.0", flow.install())  # the stand-in builds 1.5.0
        self.assertEqual(flow.load()["run"]["papercrane"], {"from": "1.4.0", "to": "1.6.0"})

    def test_no_end_while_it_installs(self):
        self.begin()

        def end_too_early(_exe):
            with self.assertRaises(flow.Refused):
                flow.end(anyway=True)
            with self.assertRaises(flow.Refused):
                flow.install()
            shutil.copy(_exe, self.exe)
        with mock.patch.object(flow, "install_program", side_effect=end_too_early):
            self.assertEqual(flow.install(), "")
        flow.end()

    def test_the_old_one_is_put_back_and_the_queue_goes_on(self):
        self.begin()
        self.broken = ("1.5.0",)
        self.assertIn("cut off\nThe old papercrane was put back.", flow.install())
        self.assertEqual(flow._read(self.exe), "1.4.0")
        self.assertFalse(flow.queue_paused())

    def test_trying_again_after_a_crash(self):
        self.begin()
        self.broken = ("1.5.0", "1.4.0")
        self.assertIn("could not be put back either", flow.install())
        self.assertFalse(os.path.exists(self.exe))
        self.broken = ()
        self.assertEqual(flow.install(), "")
        self.assertEqual(flow._read(self.exe), "1.5.0")
        self.assertEqual(flow._read(os.path.join(flow.folder(), "papercrane-before.exe")), "1.4.0")

    def test_a_queue_the_owner_paused_stays_paused(self):
        self.queue(True)
        self.begin()
        self.assertEqual(flow.install(), "")
        flow.end()
        self.assertTrue(flow.queue_paused())


class CallTest(unittest.TestCase):
    def test_a_time_limit_ends_the_wait_for_grandchildren_too(self):
        child = "import subprocess, sys; subprocess.run([sys.executable, '-c', 'import time; time.sleep(8)'])"
        begun = time.time()
        with self.assertRaises(flow.Refused):
            flow.call([sys.executable, "-c", child], timeout=1)
        self.assertLess(time.time() - begun, 6)


class RunHookTest(Case):
    """Chats use the hooks of the newest installed copy."""

    def setUp(self):
        super().setUp()
        self.newer = os.path.join(self.base, "newer")
        self.write(json.dumps({"plugins": {"papercrane@papercrane": [
            {"version": "99.0.0", "installPath": self.newer}]}}), "config", "plugins", "installed_plugins.json")

    def hook(self, name="guard_git", command="git stash"):
        project = os.path.join(self.base, "dry")
        if not os.path.isdir(project):
            self.project("dry", "DRY")
        done = subprocess.run([sys.executable, os.path.join(HOOKS, "run_hook.py"), name], capture_output=True, text=True,
                              input=json.dumps({"cwd": project, "tool_input": {"command": command}}))
        return done.returncode, done.stdout, done.stderr

    def test_without_a_newer_copy(self):
        code, _out, err = self.hook()
        self.assertEqual(code, 2)
        self.assertIn("git stash", err)
        self.assertEqual(self.hook(command="git status")[0], 0)
        self.assertIn("DRY-<number>", self.hook("session_start")[1])

    def test_the_newer_copy_decides(self):
        self.write("import sys\nprint(len(sys.stdin.read()) > 9)\nsys.stderr.write('papercrane: new rule')\nsys.exit(2)\n",
                   "newer", "hooks", "guard_git.py")
        self.assertEqual(self.hook(command="git status"), (2, "True\n", "papercrane: new rule"))

    def test_a_broken_newer_copy_is_passed_over(self):
        # No Python, other arguments, and a bug that the guard would otherwise swallow.
        with open(os.path.join(HOOKS, "guard_git.py"), encoding="utf-8") as f:
            bug = f.read().replace("def main():", "def main():\n    return missing", 1)
        for broken in ("this is no Python", "import argparse\np = argparse.ArgumentParser()\np.add_argument('x')\n"
                       "p.parse_args()\n", bug):
            shutil.copytree(HOOKS, os.path.join(self.newer, "hooks"), dirs_exist_ok=True)
            self.write(broken, "newer", "hooks", "guard_git.py")
            self.assertEqual(self.hook()[0], 2)
            self.assertEqual(self.hook(command="git status")[0], 0)


if __name__ == "__main__":
    unittest.main()
