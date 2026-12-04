"""Tests for the Strata runner. Run: python -m unittest discover -s tests"""

import contextlib
import http.server
import io
import json
import os
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import unittest

HOOKS = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "hooks")
sys.path.insert(0, HOOKS)

import strata_run  # noqa: E402
from strata_run import (  # noqa: E402
    WORKER_RULES, acquire_lock, brief_with_commands, build_command, build_env, check_strata, release_lock,
    run,
)

FAKE_CLI = [sys.executable, os.path.join(os.path.dirname(os.path.abspath(__file__)), "fake_claude.py")]

STRATA_MODELS = {"object": "list", "data": [{
    "id": "iq3_s", "object": "model", "status": {"value": "loaded"},
    "context_length": 131072, "meta": {"n_ctx": 131072},
}]}


class FakeStrata:
    """Serves GET /v1/models with the given body on a free local port."""

    def __init__(self, body):
        payload = json.dumps(body).encode()

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                self.send_response(200 if self.path == "/v1/models" else 404)
                self.send_header("content-type", "application/json")
                self.end_headers()
                self.wfile.write(payload)

            def log_message(self, *args):
                pass

        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.url = "http://127.0.0.1:%d" % self.server.server_address[1]
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def close(self):
        self.server.shutdown()
        self.server.server_close()


def value_after(cmd, flag):
    return cmd[cmd.index(flag) + 1]


def values_after(cmd, flag):
    start = cmd.index(flag) + 1
    end = start
    while end < len(cmd) and not cmd[end].startswith("--"):
        end += 1
    return cmd[start:end]


class CheckTest(unittest.TestCase):
    def serve(self, body):
        strata = FakeStrata(body)
        self.addCleanup(strata.close)
        return strata.url

    def test_check_reports_model_and_context(self):
        url = self.serve(STRATA_MODELS)
        self.assertEqual(check_strata(url), {"ok": True, "model": "iq3_s", "context": 131072})

    def test_check_no_model_loaded(self):
        self.assertFalse(check_strata(self.serve({"data": []}))["ok"])
        unloaded = {"data": [{"id": "iq3_s", "status": {"value": "unloaded"}}]}
        self.assertFalse(check_strata(self.serve(unloaded))["ok"])

    def test_check_not_json(self):
        self.assertFalse(check_strata(self.serve("not a list"))["ok"])

    def test_check_odd_context_value(self):
        body = {"data": [{"id": "m", "context_length": "lots"}]}
        self.assertEqual(check_strata(self.serve(body))["context"], 32768)

    def test_runner_has_its_own_config_folder(self):
        os.environ.pop("STRATA_CONFIG_DIR", None)
        self.assertTrue(strata_run.config_dir().endswith(".claude-strata-runner"))

    def test_check_not_running(self):
        result = check_strata("http://127.0.0.1:1", timeout=1)
        self.assertFalse(result["ok"])
        self.assertIn("127.0.0.1:1", result["reason"])


class CommandTest(unittest.TestCase):
    def test_command_limits_tools(self):
        cmd = build_command(["claude"], "python tools/run_tests.py", ["docs.python.org"])
        self.assertIn("-p", cmd)
        self.assertEqual(value_after(cmd, "--permission-mode"), "dontAsk")
        self.assertEqual(value_after(cmd, "--tools"), "Read,Glob,Grep,Edit,Write,Bash,WebFetch")
        allowed = values_after(cmd, "--allowedTools")
        self.assertIn("Bash(python tools/run_tests.py)", allowed)
        self.assertIn("WebFetch(domain:docs.python.org)", allowed)
        self.assertNotIn("WebSearch", " ".join(cmd))
        for flag in ("--strict-mcp-config", "--disable-slash-commands"):
            self.assertIn(flag, cmd)
        self.assertEqual(value_after(cmd, "--setting-sources"), "user")
        self.assertEqual(value_after(cmd, "--output-format"), "json")

    def test_command_sets_effort(self):
        self.assertEqual(value_after(build_command(["claude"], "t", []), "--effort"), "medium")
        self.assertEqual(value_after(build_command(["claude"], "t", [], effort="high"), "--effort"), "high")
        with self.assertRaises(ValueError):
            build_command(["claude"], "t", [], effort="huge")

    def test_command_allows_listed_commands_and_read_only_git(self):
        cmd = build_command(["claude"], "t", [], commands=["npm run format", "npm test:*", "t"])
        allowed = values_after(cmd, "--allowedTools")
        for rule in ("Bash(t)", "Bash(npm run format)", "Bash(npm test:*)",
                     "Bash(git status)", "Bash(git diff)"):
            self.assertIn(rule, allowed)
        self.assertEqual(allowed.count("Bash(t)"), 1)
        self.assertNotIn("Bash(git commit)", allowed)
        self.assertFalse(any("worktree" in rule for rule in allowed))

    def test_brief_ends_with_the_commands(self):
        text = brief_with_commands("Do it.\n", "python t.py", ["npm test:*"])
        self.assertTrue(text.startswith("Do it.\n\n## Commands you can run"))
        self.assertIn("- `python t.py`", text)
        self.assertIn("- `npm test` followed by any arguments", text)
        self.assertIn("- `git diff`", text)

    def test_brief_ends_with_the_worker_rules(self):
        text = brief_with_commands("Do it.\n", "python t.py")
        self.assertTrue(text.endswith(WORKER_RULES))
        self.assertLess(text.index("## Commands you can run"), text.index("## How to work"))
        self.assertIn("Do not commit", WORKER_RULES)

    def test_command_without_domains_has_no_webfetch(self):
        cmd = build_command(["claude"], "t", [])
        self.assertNotIn("WebFetch", " ".join(cmd))

    def test_env_points_at_strata_and_drops_inherited(self):
        env = build_env({"ANTHROPIC_API_KEY": "x", "CLAUDE_CODE_ENTRYPOINT": "y", "PATH": "p"},
                        "http://h:1", "iq3_s", 131072, "/c")
        self.assertNotIn("ANTHROPIC_API_KEY", env)
        self.assertNotIn("CLAUDE_CODE_ENTRYPOINT", env)
        self.assertEqual(env["PATH"], "p")
        self.assertEqual(env["ANTHROPIC_BASE_URL"], "http://h:1")
        self.assertEqual(env["CLAUDE_CONFIG_DIR"], "/c")
        for key in ("ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL",
                    "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL",
                    "CLAUDE_CODE_SUBAGENT_MODEL"):
            self.assertEqual(env[key], "iq3_s")
        self.assertEqual(env["CLAUDE_CODE_MAX_CONTEXT_TOKENS"], "131072")
        self.assertEqual(env["CLAUDE_CODE_AUTO_COMPACT_WINDOW"], "131072")


class RunTest(unittest.TestCase):
    def setUp(self):
        self.base = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.base, ignore_errors=True)
        self.tree = os.path.join(self.base, "tree")
        os.makedirs(self.tree)
        subprocess.run(["git", "init", "-q", self.tree], check=True)
        self.config = os.path.join(self.base, "config")
        self.lock = os.path.join(self.config, "strata-run.lock")
        strata = FakeStrata(STRATA_MODELS)
        self.addCleanup(strata.close)
        self.url = strata.url

    def go(self, brief, url=None, timeout_s=60):
        return run(self.tree, brief, "python -m unittest", [], FAKE_CLI,
                   url or self.url, self.config, timeout_s=timeout_s)

    def test_run_reports_changed_files(self):
        result = self.go("write a.txt")
        self.assertEqual(result["status"], "done")
        self.assertEqual(result["changed_files"], ["a.txt"])
        self.assertEqual(result["turns"], 2)

    def test_error_result_is_failed(self):
        self.assertEqual(self.go("error")["status"], "failed")

    def test_unparseable_output_is_failed(self):
        result = self.go("garbage")
        self.assertEqual(result["status"], "failed")
        self.assertIn("not json", result["summary"])

    def test_denials_are_reported(self):
        self.assertEqual(self.go("deny")["denied_tools"], ["Bash"])

    def test_timeout_stops_the_run(self):
        started = time.monotonic()
        result = self.go("sleep 30", timeout_s=2)
        self.assertEqual(result["status"], "timeout")
        self.assertLess(time.monotonic() - started, 10)

    def test_no_limit_by_default(self):
        result = run(self.tree, "sleep 2", "python -m unittest", [], FAKE_CLI, self.url,
                     self.config)
        self.assertEqual(result["status"], "done")

    def test_second_run_is_busy(self):
        self.assertTrue(acquire_lock(self.lock))
        self.addCleanup(release_lock, self.lock)
        result = self.go("write a.txt")
        self.assertEqual(result["status"], "busy")
        self.assertFalse(os.path.exists(os.path.join(self.tree, "a.txt")))

    def test_stale_lock_is_taken_over(self):
        os.makedirs(self.config, exist_ok=True)
        with open(self.lock, "w") as handle:
            handle.write("999999999")
        self.assertEqual(self.go("write a.txt")["status"], "done")

    def test_strata_down_is_unavailable(self):
        result = self.go("write a.txt", url="http://127.0.0.1:1")
        self.assertEqual(result["status"], "unavailable")
        self.assertFalse(os.path.exists(os.path.join(self.tree, "a.txt")))

    def test_lock_released_after_failure(self):
        self.go("error")
        self.assertTrue(acquire_lock(self.lock))
        release_lock(self.lock)

    def test_ignored_and_already_dirty_files_are_listed(self):
        with open(os.path.join(self.tree, ".gitignore"), "w") as handle:
            handle.write("secret.txt\n")
        for name in ("secret.txt", "dirty.txt"):
            with open(os.path.join(self.tree, name), "w") as handle:
                handle.write("before\n")
        time.sleep(0.05)
        self.assertEqual(self.go("write secret.txt")["changed_files"], ["secret.txt"])
        self.assertEqual(self.go("write dirty.txt")["changed_files"], ["dirty.txt"])

    def test_old_lock_of_a_running_process_is_taken_over(self):
        os.makedirs(self.config, exist_ok=True)
        with open(self.lock, "w") as handle:
            handle.write("%d %d" % (os.getpid(), time.time() - 10000))
        self.assertEqual(self.go("write a.txt")["status"], "done")

    def test_settings_that_widen_permissions_are_refused(self):
        os.makedirs(self.config, exist_ok=True)
        with open(os.path.join(self.config, "settings.json"), "w") as handle:
            json.dump({"permissions": {"allow": ["Bash"]}}, handle)
        result = self.go("write a.txt")
        self.assertEqual(result["status"], "unavailable")
        self.assertIn("settings.json", result["summary"])
        self.assertFalse(os.path.exists(os.path.join(self.tree, "a.txt")))

    def test_missing_worktree_is_reported(self):
        result = run(os.path.join(self.base, "nope"), "write a.txt", "t", [], FAKE_CLI,
                     self.url, self.config)
        self.assertEqual(result["status"], "failed")
        self.assertIn("nope", result["summary"])

    def test_main_exit_codes(self):
        quiet = contextlib.redirect_stdout(io.StringIO())
        quiet.__enter__()
        self.addCleanup(quiet.__exit__, None, None, None)
        brief = os.path.join(self.base, "brief.txt")
        os.environ["STRATA_BASE_URL"] = self.url
        os.environ["STRATA_CONFIG_DIR"] = self.config
        self.addCleanup(os.environ.pop, "STRATA_BASE_URL", None)
        self.addCleanup(os.environ.pop, "STRATA_CONFIG_DIR", None)
        original = strata_run.find_cli
        strata_run.find_cli = lambda: FAKE_CLI
        self.addCleanup(setattr, strata_run, "find_cli", original)
        args = ["run", "--worktree", self.tree, "--brief-file", brief, "--test-command", "t"]
        for text, code in (("write b.txt", 0), ("error", 1)):
            with open(brief, "w", encoding="utf-8") as handle:
                handle.write(text)
            self.assertEqual(strata_run.main(args), code)
        self.assertTrue(acquire_lock(self.lock))
        self.addCleanup(release_lock, self.lock)
        self.assertEqual(strata_run.main(args), 3)
        self.assertEqual(strata_run.main(["run"]), 2)
        self.assertEqual(strata_run.main(args + ["--effort", "huge"]), 2)


if __name__ == "__main__":
    unittest.main()
