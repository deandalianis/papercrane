"""Tests for the Strata runner. Run: python -m unittest discover -s tests"""

import http.server
import json
import os
import sys
import threading
import unittest

HOOKS = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "hooks")
sys.path.insert(0, HOOKS)

from strata_run import build_command, build_env, check_strata  # noqa: E402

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


if __name__ == "__main__":
    unittest.main()
