"""Tests for hooks/work_choices.py."""

import json
import os
import re
import subprocess
import sys
import tempfile
import unittest

HOOKS = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "hooks")
sys.path.insert(0, HOOKS)

from work_choices import DEFAULTS, choices, ratings, table  # noqa: E402


class WorkChoices(unittest.TestCase):
    def test_defaults(self):
        levels, items, unknown = choices({}, {})
        self.assertEqual((levels, items, unknown), (DEFAULTS, 0, []))
        rows = dict(table(levels))
        self.assertEqual(rows["Item session"], [("sonnet", "medium"), ("sonnet", "medium"), ("opus", "high")])
        self.assertEqual(rows["Code reviewer"], rows["Item session"])
        self.assertEqual(rows["Review after a rebase"], [("sonnet", "low"), ("sonnet", "medium"), ("opus", "medium")])
        self.assertEqual(rows["Merge train"], [("sonnet", "medium"), ("sonnet", "medium"), ("opus", "medium")])
        self.assertEqual(rows["Read-only helper"], [("haiku", "low"), ("haiku", "low"), ("sonnet", "low")])

    def test_the_page_is_followed_and_the_project_wins(self):
        saved = {"easy": {"model": "haiku", "effort": "low"}, "hard": {"model": "fable", "effort": "max"}, "items": 4}
        levels, items, _ = choices({}, saved)
        self.assertEqual((levels["easy"], levels["medium"], levels["hard"], items),
                         (("haiku", "low"), ("sonnet", "medium"), ("fable", "max"), 4))
        levels, items, unknown = choices(
            {"Easy items": "Sonnet", "Hard items": "Opus, `xhigh`", "Items at once": "2 (slow tests)"}, saved)
        self.assertEqual((levels["easy"], levels["hard"], items, unknown),
                         (("sonnet", "low"), ("opus", "xhigh"), 2, []))
        self.assertEqual(choices({"Items at once": "no limit"}, saved)[1], 0)

    def test_a_helper_is_never_stronger_than_the_item(self):
        rows = dict(table(choices({"Hard items": "haiku, low"}, {})[0]))
        self.assertEqual(rows["Read-only helper"][2], ("haiku", "low"))
        self.assertEqual(rows["Review after a rebase"][2], ("haiku", "low"))

    def test_who_may_change_a_rating(self):
        self.assertEqual(ratings({}, {}), ("auto", []))
        self.assertEqual(ratings({}, {"ratings": "lower"}), ("lower", []))
        self.assertEqual(ratings({"Ratings": "ask (money)"}, {"ratings": "lower"}), ("ask", []))
        self.assertEqual(ratings({"Ratings": "maybe"}, {"ratings": []}), ("auto", ["Ratings: maybe"]))

    def test_nonsense_is_ignored(self):
        bad = {"easy": {"model": "gpt", "effort": 3}, "medium": "x", "hard": None, "items": True}
        self.assertEqual(choices({}, bad)[:2], (DEFAULTS, 0))
        levels, items, unknown = choices({"Easy items": "turbo", "Items at once": "many"}, {})
        self.assertEqual((levels, items), (DEFAULTS, 0))
        self.assertEqual(unknown, ["Easy items: turbo", "Items at once: many"])

    def test_the_program_reads_both_files(self):
        home, project = tempfile.mkdtemp(), tempfile.mkdtemp()
        os.mkdir(os.path.join(project, ".git"))
        with open(os.path.join(project, "AGENTS.md"), "w", encoding="utf-8") as handle:
            handle.write("## Workflow settings\n\n- Owner: Sam\n- **Hard items:** Opus, max\n")
        run = lambda: subprocess.run(
            [sys.executable, os.path.join(HOOKS, "work_choices.py"), project], capture_output=True,
            text=True, check=True, env=dict(os.environ, PAPERCRANE_HOME=home)).stdout
        self.assertIn("no limit", run())
        config = os.path.join(home, "config.json")
        with open(config, "w", encoding="utf-8") as handle:
            json.dump({"workflow": {"medium": {"model": "opus", "effort": "low"}, "items": 3}}, handle)
        out = run()
        self.assertIn("| Item session | sonnet, medium | opus, low | opus, max |", out)
        self.assertIn("at once in this project: 3", out)
        self.assertIn("Ratings: a coordinator may change one by itself, higher or lower", out)
        with open(config, "w", encoding="utf-8") as handle:
            handle.write("{broken")
        self.assertIn("no limit", run())


class SameDefaults(unittest.TestCase):
    def test_the_queue_and_the_page_have_the_same_defaults(self):
        root = os.path.dirname(HOOKS)
        with open(os.path.join(root, "internal", "config", "config.go"), encoding="utf-8") as handle:
            go = re.findall(r'(Easy|Medium|Hard): Level\{"(\w+)", "(\w+)"\}', handle.read())
        with open(os.path.join(root, "internal", "server", "page.html"), encoding="utf-8") as handle:
            line = next(l for l in handle if l.startswith("$('levelDefaults')"))
        page = re.findall(r"(easy|medium|hard): \{ model: '(\w+)', effort: '(\w+)' \}", line)
        for found in (go, page):
            self.assertEqual({level.lower(): (m, e) for level, m, e in found}, DEFAULTS)


if __name__ == "__main__":
    unittest.main()
