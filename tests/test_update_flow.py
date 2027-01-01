"""Tests for updates that pause and resume the running chats.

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
import unittest
from unittest import mock

HOOKS = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "hooks")
sys.path.insert(0, HOOKS)

import pause_state  # noqa: E402
import update_flow as flow  # noqa: E402

AGENTS = "## Workflow settings\n\n- Owner: Dean\n- Plane project: %s\n- Test command: t\n"
PARTS = {"plugin": {"from": "0.7.0", "to": "0.8.0"}, "buildq": {"from": "1.4.0", "to": "1.5.0"}}


def git(folder, *args):
    subprocess.run(["git", "-C", folder, "-c", "user.name=t", "-c", "user.email=t@t"] + list(args), check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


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
            {"id": "a", "title": "DRY-12", "cwd": self.dry, "startedBy": "boss"},
            {"id": "b", "title": "WET-3", "cwd": self.wet},
            {"id": "c", "title": "a chat", "cwd": self.plain},
            {"id": "me", "title": "this one", "cwd": self.dry},
        ]

    def states(self):
        return {c["id"]: c["state"] for c in flow.load()["run"]["chats"]}

    def test_pauses_everything_and_resumes_it(self):
        flow.begin(self.chats, driver="me", parts=PARTS)
        self.assertEqual(self.states(), {"a": "asked", "b": "asked", "c": "asked", "boss": "stopped"})
        self.assertIn("buildq 1.5.0 and plugin 0.8.0", pause_state.load(self.dry)["all"]["reason"])
        self.assertTrue(pause_state.load(self.wet)["all"])
        flow.stopped("a", "tests next", "DRY-12")
        flow.stopped("b", "all done", finished=True)
        self.assertEqual(pause_state.load(self.dry)["items"]["DRY-12"]["stopped"]["where"], "tests next")
        self.assertEqual([c["id"] for c in flow.wait(0)], ["c"])

        first = flow.next_chats(2)
        # "b" has nothing left to do, and "c" never said where it stopped.
        self.assertEqual([c["id"] for c, _text in first], ["a", "c"])
        self.assertIn("where you stopped: tests next", first[0][1])
        self.assertEqual(pause_state.load(self.dry), {"all": None, "items": {}})
        self.assertIsNone(pause_state.load(self.wet)["all"])
        with self.assertRaises(flow.Refused):
            flow.end()
        last = flow.next_chats(5)
        self.assertEqual([c["id"] for c, _text in last], ["boss"])
        self.assertIn("On every wake", last[0][1])
        for chat in ("a", "c", "boss"):
            flow.mark(chat, "resumed")
        flow.end()
        self.assertIsNone(flow.load()["run"])

    def test_what_the_owner_paused_stays_paused(self):
        pause_state.pause(self.wet, reason="holiday")
        run = flow.begin(self.chats, driver="me", parts=PARTS)
        self.assertEqual(run["projects"], [self.dry])
        # The owner pauses the other project too while the update goes on.
        pause_state.pause(self.dry, reason="not today")
        self.assertEqual([c["id"] for c, _text in flow.next_chats(9)], ["c"])
        self.assertEqual(self.states()["a"], "left")
        self.assertEqual(self.states()["boss"], "left")
        flow.mark("c", "resumed")
        self.assertIn("Still paused by the owner: " + self.dry, flow.end())
        self.assertEqual(pause_state.load(self.dry)["all"]["reason"], "not today")
        self.assertEqual(pause_state.load(self.wet)["all"]["reason"], "holiday")

    def test_finishing_first_and_then_stopping_now(self):
        run = flow.begin(self.chats, mode="finish", driver="me", parts=PARTS)
        self.assertTrue(pause_state.finishing(pause_state.load(self.dry)))
        self.assertIn("start nothing new", flow.stop_text(run))
        flow.stopped("a", "waits for the owner", "DRY-12")
        run = flow.set_mode("now")
        self.assertFalse(pause_state.finishing(pause_state.load(self.dry)))
        self.assertIn("safe point", flow.stop_text(run))
        self.assertEqual([c["id"] for c in flow.waiting(run)], ["b", "c"])

    def test_one_update_at_a_time(self):
        flow.begin(self.chats, parts=PARTS)
        with self.assertRaises(flow.Refused):
            flow.begin(self.chats, parts=PARTS)

    def test_command_line(self):
        with flow.editing() as state:
            state["checked"] = {"at": 0, "parts": PARTS}
        code, out, _err = self.run_tool("begin", "--chats", "-", stdin=json.dumps(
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
        self.assertEqual(self.run_tool("begin", "--chats", "-", stdin="{oops")[0], 1)

    def test_a_broken_state_file_is_an_empty_one(self):
        self.write("[oops", "config", "dean-agent-workflow", "update.json")
        self.assertIsNone(flow.load()["run"])

    def test_restart(self):
        flow.begin(self.chats, parts=PARTS)
        for before, here, told in (("1 x", "1 x", False), ("1 x", "2 y", True), ("", "2 y", None), ("1 x", "", None)):
            with mock.patch.object(flow, "app_instance", return_value=before):
                flow.before_restart()
            with mock.patch.object(flow, "app_instance", return_value=here):
                self.assertIs(flow.restarted(), told)


class VersionsTest(Case):
    def setUp(self):
        super().setUp()
        self.repo = self.project("dry", "DRY")
        source = os.path.join(self.base, "source")
        self.release("0.8.0", "1.5.0", first=True)
        os.makedirs(os.path.join(self.config, "plugins", "marketplaces"))
        git(self.base, "clone", source, flow.clone())
        self.installed("0.7.0")
        for what, value in (("buildq_exe", "buildq"), ("buildq_version", "1.4.0")):
            patch = mock.patch.object(flow, what, return_value=value)
            patch.start()
            self.addCleanup(patch.stop)

    def release(self, plugin, buildq, first=False):
        self.write(json.dumps({"version": plugin}), "source", ".claude-plugin", "plugin.json")
        self.write('const Version = "%s"\n' % buildq, "source", "buildq", "internal", "server", "http.go")
        source = os.path.join(self.base, "source")
        if first:
            git(source, "init", "-b", "main")
        git(source, "add", ".")
        git(source, "commit", "-m", "release")

    def installed(self, version, where="x"):
        self.write(json.dumps({"version": 2, "plugins": {
            flow.PLUGIN_ID: [{"version": version, "installPath": where}], "other@other": [{"version": "1"}]}}),
            "config", "plugins", "installed_plugins.json")

    def test_offers_until_someone_asks(self):
        text = flow.offer(self.repo)
        self.assertIn("buildq 1.5.0 (installed: 1.4.0); plugin 0.8.0 (installed: 0.7.0)", text)
        self.assertEqual(flow.offer(self.project("plain")), "")
        flow.answer("asked")
        self.assertEqual(flow.offer(self.repo), "")
        with flow.editing() as state:
            state["answer"]["until"] = 1
        self.assertNotEqual(flow.offer(self.repo), "")
        flow.answer("skip")
        self.assertEqual(flow.offer(self.repo), "")
        self.release("0.9.0", "1.5.0")
        self.assertEqual(flow.offer(self.repo), "")  # looked a moment ago
        flow.check(force=True)
        self.assertIn("plugin 0.9.0", flow.offer(self.repo))

    def test_nothing_newer(self):
        self.installed("0.8.0")
        with mock.patch.object(flow, "buildq_version", return_value="1.6.0"):
            self.assertEqual(flow.check(force=True), {})
        self.assertEqual(flow.offer(self.repo), "")

    def test_no_connection(self):
        shutil.rmtree(os.path.join(self.base, "source"), ignore_errors=True)
        os.rename(flow.clone(), flow.clone() + "-gone")
        self.assertEqual(flow.offer(self.repo), "")
        with self.assertRaises(flow.Refused):
            flow.check(force=True)

    def begin(self):
        flow.begin([], parts={"plugin": PARTS["plugin"]})

    def test_a_plugin_update_that_fails_is_put_back(self):
        self.begin()

        def update(args, **_more):
            if args[1:3] == ["plugin", "update"]:
                self.installed("0.8.0", os.path.join(self.base, "nowhere"))
            return ""
        with mock.patch.object(flow, "claude_exe", return_value="claude"), \
                mock.patch.object(flow, "call", side_effect=update):
            installed, failed = flow.install()
        self.assertEqual(installed, [])
        self.assertIn("was put back", failed["plugin"])
        self.assertEqual(flow.installed_record(self.config)[0], "0.7.0")
        self.assertFalse(flow.load()["run"]["restart"])

    def test_a_plugin_update_needs_a_restart(self):
        self.begin()

        def update(args, **_more):
            if args[1:3] == ["plugin", "update"]:
                self.installed("0.8.0", os.path.dirname(HOOKS))
            return ""
        with mock.patch.object(flow, "claude_exe", return_value="claude"), \
                mock.patch.object(flow, "call", side_effect=update):
            self.assertEqual(flow.install(), (["plugin"], {}))
        self.assertTrue(flow.load()["run"]["restart"])
        self.assertIn("Read the skills you use again", flow.news(flow.load()["run"]))

    def test_buildq_is_put_back(self):
        flow.begin([], parts={"buildq": PARTS["buildq"]})
        exe = self.write("old", "bin", "buildq.exe")
        ran = []

        def call(args, **_more):
            ran.append([os.path.basename(args[0])] + args[1:2])
            if os.path.basename(args[0]) == "buildq-new.exe":
                raise flow.Refused("no room")
            return ""
        with mock.patch.object(flow, "buildq_exe", return_value=exe), mock.patch.object(flow, "call", side_effect=call), \
                mock.patch.object(flow.shutil, "which", return_value="go"), \
                mock.patch.object(flow, "buildq_version", return_value="1.5.0"):
            _installed, failed = flow.install()
        self.assertEqual(ran, [["go", "build"], ["buildq-new.exe", "install"], ["buildq-before.exe", "install"]])
        self.assertIn("no room\nThe old buildq was put back.", failed["buildq"])


if __name__ == "__main__":
    unittest.main()
