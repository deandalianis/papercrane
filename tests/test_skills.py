"""Checks that the skills' cross-references still point somewhere.

Skills link to each other's files and name each other's sections, and the rules the
SessionStart hook prints name skills and sections too. A rename that misses one of
them leaves agents following a dead reference, so these tests fail on:
- a SKILL.md whose front matter lacks a name matching its folder, or a description;
- a relative Markdown link to a file that does not exist;
- a section named as `<skill> "<Heading>"`, `<skill>, "<Heading>"`,
  `"<Heading>" in <skill>` or `<skill> ("<Heading>")` that is no heading in that skill;
- a section named as `see "<Heading>"` or `under "<Heading>"` that is no heading in
  the plugin (the parts of a work item's description, such as "Done when", excepted);
- a `<skill>/<file>.md` path, or a skill name in the session-start rules, that does
  not exist.

Run: python -m unittest discover -s tests
"""

import os
import re
import unittest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SKILLS = os.path.join(ROOT, "skills")
RULES = os.path.join(ROOT, "hooks", "session_start.py")

NAME = r"`?([a-z]+(?:-[a-z]+)+)`?"
HEADING = r'"([^"\n]{3,60})"'
QUALIFIED = [
    re.compile(NAME + r",?\s+\(?" + HEADING),       # coordinate-items "Status lines"
    re.compile(HEADING + r"\s+in\s+" + NAME),       # "Asking the owner" in `pick-up-item`
]
UNQUALIFIED = re.compile(r"\b(?:see|under)\s+" + HEADING)
LINK = re.compile(r"\]\(([^)\s]+)\)")
# Parts of a work item's description, named in quotes but not headings.
ITEM_PARTS = {"done when", "blocked by", "difficulty"}
SKILL_PATH = re.compile(r"\b([a-z]+(?:-[a-z]+)+)/([\w-]+\.md)\b")


def skill_names():
    return sorted(
        d for d in os.listdir(SKILLS) if os.path.isfile(os.path.join(SKILLS, d, "SKILL.md"))
    )


def markdown_files():
    for folder, _dirs, files in os.walk(SKILLS):
        for name in files:
            if name.endswith(".md"):
                yield os.path.join(folder, name)


def read(path):
    with open(path, encoding="utf-8") as f:
        return f.read()


def headings_in(paths):
    found = set()
    for path in paths:
        for line in read(path).splitlines():
            match = re.match(r"^#{1,6}\s+(.*?)\s*$", line)
            if match:
                found.add(match.group(1).strip().strip("`*").lower())
    return found


def skill_headings(name):
    folder = os.path.join(SKILLS, name)
    return headings_in(
        os.path.join(folder, f) for f in os.listdir(folder) if f.endswith(".md")
    )


def prose(text):
    """Text without fenced code blocks, where quotes are examples, not references."""
    return re.sub(r"```.*?```", "", text, flags=re.S)


class SkillsTest(unittest.TestCase):
    def setUp(self):
        self.skills = skill_names()
        self.all_headings = headings_in(markdown_files())
        self.sources = list(markdown_files()) + [RULES]

    def test_front_matter(self):
        for name in self.skills:
            with self.subTest(skill=name):
                text = read(os.path.join(SKILLS, name, "SKILL.md"))
                front = re.match(r"^---\n(.*?)\n---\n", text, re.S)
                self.assertIsNotNone(front, "no front matter")
                self.assertRegex(front.group(1), r"(?m)^name:\s*" + re.escape(name) + r"\s*$")
                self.assertRegex(front.group(1), r"(?m)^description:\s*\S")

    def test_relative_links_exist(self):
        for path in markdown_files():
            for target in LINK.findall(read(path)):
                if re.match(r"^[a-z]+:", target) or target.startswith("#"):
                    continue
                with self.subTest(file=os.path.relpath(path, ROOT), link=target):
                    full = os.path.normpath(os.path.join(os.path.dirname(path), target.split("#")[0]))
                    self.assertTrue(os.path.exists(full), "missing " + full)

    def test_named_sections_exist(self):
        for path in self.sources:
            text = prose(read(path))
            where = os.path.relpath(path, ROOT)
            for pattern in QUALIFIED:
                for match in pattern.finditer(text):
                    groups = match.groups()
                    name, heading = (groups if pattern is QUALIFIED[0] else groups[::-1])
                    if name not in self.skills:
                        continue
                    with self.subTest(file=where, ref='%s "%s"' % (name, heading)):
                        self.assertIn(heading.lower(), skill_headings(name))
            for heading in UNQUALIFIED.findall(text):
                if heading.lower() in ITEM_PARTS:
                    continue
                with self.subTest(file=where, ref='"%s"' % heading):
                    self.assertIn(heading.lower(), self.all_headings)

    def test_skill_paths_exist(self):
        for path in self.sources:
            for name, filename in SKILL_PATH.findall(read(path)):
                if name not in self.skills and not os.path.isdir(os.path.join(SKILLS, name)):
                    continue
                with self.subTest(file=os.path.relpath(path, ROOT), path=name + "/" + filename):
                    self.assertTrue(os.path.isfile(os.path.join(SKILLS, name, filename)))

    def test_rules_name_real_skills(self):
        text = read(RULES)
        rules = text[text.index('RULES = """'):text.index('"""', text.index('RULES = """') + 11)]
        named = set(re.findall(r"\b([a-z]+(?:-[a-z]+){1,2})\b", rules))
        candidates = {n for n in named if n.endswith(("-item", "-items", "-session",
                                                       "-branch", "-work", "-plane",
                                                       "-workflow"))}
        candidates -= {"dean-agent-workflow"}
        for name in sorted(candidates):
            with self.subTest(skill=name):
                self.assertIn(name, self.skills)


if __name__ == "__main__":
    unittest.main()
