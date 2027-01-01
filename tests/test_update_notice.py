"""Tests for the update notice hook. Run: python -m unittest discover -s tests"""

import json
import os
import shutil
import sys
import tempfile
import unittest

HOOKS = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "hooks")
sys.path.insert(0, HOOKS)

from update_notice import notice_for, version_tuple  # noqa: E402


class UpdateNoticeTest(unittest.TestCase):
    def setUp(self):
        self.base = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.base, ignore_errors=True)
        # A project that uses the workflow.
        self.project = os.path.join(self.base, "project")
        os.makedirs(os.path.join(self.project, ".git"))
        self.write(os.path.join(self.project, "AGENTS.md"),
                   "## Workflow settings\n\n- Owner: Dean\n- Plane project: DRY\n")
        # The copy of the plugin this session loaded.
        self.root = os.path.join(self.base, "loaded")
        self.write(os.path.join(self.root, ".claude-plugin", "plugin.json"),
                   json.dumps({"version": "0.3.2"}))
        # A newer installed copy.
        self.new_copy = os.path.join(self.base, "cache", "0.3.3")
        os.makedirs(os.path.join(self.new_copy, "skills"))
        self.config = os.path.join(self.base, "config")
        self.install("0.3.3", self.new_copy)
        self.markers = os.path.join(self.base, "markers")

    def write(self, path, text):
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w", encoding="utf-8") as f:
            f.write(text)

    def install(self, version, path):
        record = {"version": 2, "plugins": {"dean-agent-workflow@dean-agent-workflow": [
            {"scope": "user", "installPath": path, "version": version}]}}
        self.write(os.path.join(self.config, "plugins", "installed_plugins.json"),
                   json.dumps(record))

    def notice(self, session="s1", cwd=None):
        event = {"session_id": session, "cwd": cwd or self.project}
        return notice_for(event, root=self.root, config_dir=self.config,
                          marker_dir=self.markers)

    def test_tells_once_per_session_and_version(self):
        text = self.notice()
        self.assertIn("updated from 0.3.2 to 0.3.3", text)
        self.assertIn(os.path.join(self.new_copy, "skills"), text)
        self.assertEqual(self.notice(), "")
        self.assertIn("0.3.3", self.notice(session="s2"))

    def test_says_whether_a_restart_is_needed(self):
        for root in (self.root, self.new_copy):
            self.write(os.path.join(root, "hooks", "hooks.json"), '{"hooks": {}}')
        self.assertIn("nothing has to be restarted", self.notice())
        self.write(os.path.join(self.new_copy, "hooks", "hooks.json"), '{"hooks": {"Stop": []}}')
        self.assertIn("once the Claude app is restarted", self.notice(session="s2"))

    def test_silent_when_not_newer(self):
        self.install("0.3.2", self.new_copy)
        self.assertEqual(self.notice(), "")
        self.install("0.3.1", self.new_copy)
        self.assertEqual(self.notice(), "")

    def test_silent_outside_workflow_projects(self):
        other = os.path.join(self.base, "other")
        os.makedirs(os.path.join(other, ".git"))
        self.assertEqual(self.notice(cwd=other), "")

    def test_silent_when_install_record_is_missing_or_bad(self):
        os.remove(os.path.join(self.config, "plugins", "installed_plugins.json"))
        self.assertEqual(self.notice(), "")
        self.write(os.path.join(self.config, "plugins", "installed_plugins.json"), "{bad")
        self.assertEqual(self.notice(), "")

    def test_versions_compare_as_numbers(self):
        self.assertGreater(version_tuple("0.10.0"), version_tuple("0.9.9"))


if __name__ == "__main__":
    unittest.main()
