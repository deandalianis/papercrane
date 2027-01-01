"""Tests for the plugin's hooks. Run: python -m unittest discover -s tests"""

import json
import os
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

HOOKS = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "hooks")
sys.path.insert(0, HOOKS)

from guard_git import check  # noqa: E402
from workflow_settings import (  # noqa: E402
    integration_branch, parse_settings, plane_key, strata_commands, strata_mode,
)

AGENTS = """# Guide

## Workflow settings

- Owner: Sam
- Plane project: SHOP
- Test command: `python tools/run_tests.py`
- No-test-run files: `*.md`

## Folder layout
- Not a setting: here
"""


class SettingsTest(unittest.TestCase):
    def test_strata_commands(self):
        self.assertEqual(strata_commands({}), [])
        self.assertEqual(
            strata_commands({"Strata commands": "`npm run format`, `npm test:*` (web)"}),
            ["npm run format", "npm test:*"])

    def test_strata_mode(self):
        self.assertEqual(strata_mode({}), "off")
        self.assertEqual(strata_mode({"Strata delegation": "Smart"}), "smart")
        self.assertEqual(strata_mode({"Strata delegation": "strata-first (easy/medium)"}), "strata-first")
        self.assertEqual(strata_mode({"Strata delegation": "always"}), "off")

    def test_reads_settings_and_strips_backticks(self):
        settings = parse_settings(AGENTS)
        self.assertEqual(settings["Owner"], "Sam")
        self.assertEqual(settings["Plane project"], "SHOP")
        self.assertEqual(settings["Test command"], "python tools/run_tests.py")
        self.assertNotIn("Not a setting", settings)

    def test_markup_notes_and_any_heading(self):
        settings = parse_settings(
            "## Workflow settings\n- **Plane project:** SHOP (main project)\n"
            "- Owner: **Sam**\n- __Test command__: `*.md`\n### Notes\n- Later: x\n"
        )
        self.assertEqual(settings["Plane project"], "SHOP (main project)")
        self.assertEqual(plane_key(settings), "SHOP")
        self.assertEqual(settings["Owner"], "Sam")
        self.assertEqual(settings["Test command"], "*.md")
        self.assertNotIn("Later", settings)

    def test_integration_branch(self):
        self.assertEqual(integration_branch(parse_settings(AGENTS)), "main")
        self.assertEqual(integration_branch({}), "main")
        self.assertEqual(integration_branch(None), "main")
        with_setting = AGENTS.replace("- No-test-run", "- Integration branch: `develop`\n- No-test-run")
        self.assertEqual(integration_branch(parse_settings(with_setting)), "develop")
        for value in ("`develop` (GitHub default)", "develop", "**develop**",
                      "refs/heads/develop", "origin/develop"):
            with self.subTest(value=value):
                settings = parse_settings("## Workflow settings\n- Integration branch: %s\n" % value)
                self.assertEqual(integration_branch(settings), "develop")

    def test_no_section_means_workflow_off(self):
        self.assertIsNone(parse_settings("# Guide\n\n## Other\n- Owner: x\n"))


class GuardTest(unittest.TestCase):
    def refused(self, command):
        return check(command, "SHOP") is not None

    def test_refuses_forbidden_commands(self):
        for command in [
            "git stash",
            "git stash push -m wip",
            "cd x && git stash pop",
            "git push --force origin HEAD:main",
            "git push -f origin main",
            "git push --force-with-lease",
            "git push origin +HEAD:main",
            "git branch -D feature-x",
            "git branch -D main",
            "git branch -D shop-1-x other",
            "git branch -d --force feature-x",
            "git -C \"D:/a b\" stash",
            'git commit -m "Add a thing"',
            "git commit -am 'Fix it'",
            'git commit -m"Add a thing"',
            'git commit -m "Bad subject" -m "Refs [SHOP-2]"',
            "git commit -m @'\nAdd a thing\n'@",
            "git --no-pager stash",
            '"C:/Program Files/Git/cmd/git.exe" stash',
            "GIT_TRACE=1 git stash",
            "git push origin :main",
            "git push --delete origin main",
            "echo hi; git stash",
        ]:
            with self.subTest(command=command):
                self.assertTrue(self.refused(command))

    def test_allows_workflow_commands(self):
        for command in [
            "git stash list",
            "git push origin HEAD:main",
            "git push -u origin shop-1-x",
            "git branch -d shop-1-x",
            "git branch -u origin/main shop-1-x",
            "git worktree remove ../shop-1",
            "git worktree remove --force ../shop-1",
            "git worktree remove -f -f ../shop-1",
            "git branch -D shop-1-x",
            "git branch -D SHOP-12-cart shop-13",
            "git branch -d --force shop-1-x",
            'git commit -m "[SHOP-12] Add a thing"',
            "git commit -m \"$(cat <<'EOF'\n[SHOP-12] Add a thing\n\nBody\nEOF\n)\"",
            "git commit --amend --no-edit",
            "git commit -F msg.txt",
            "git status && python -m unittest",
            "git log --oneline",
            'grep -n "never use git stash" AGENTS.md',
            "echo use git push --force never",
            'git commit -m "[SHOP-1] Fix push; git stash removed"',
            "git commit -m @'\n[SHOP-3] Add a thing\n\nBody\n'@",
            "cat > notes.md <<'EOF'\ngit stash\ngit push --force\nEOF\ngit status",
            "git push origin --delete shop-1-x",
        ]:
            with self.subTest(command=command):
                self.assertFalse(self.refused(command))

    def test_refuses_git_behind_keywords_wrappers_and_shells(self):
        for command in [
            "if true; then git stash; fi",
            "for b in x; do git branch -D $b; done",
            "{ git stash; }",
            "! git stash",
            "command git stash",
            "exec git stash",
            "time git stash",
            "nohup git stash",
            "sudo -u me git stash",
            "env A=1 git stash",
            "echo x | xargs git stash",
            "echo x | xargs -n 1 git branch -D",
            'bash -c "git stash"',
            "sh -c 'git stash'",
            "bash -lc 'cd x && git stash'",
            "cmd /c git stash",
            'powershell -NoProfile -Command "git stash"',
            'pwsh -c "git stash"',
            "powershell git stash",
            "pwsh -EncodedCommand ZwBpAHQAIABzAHQAYQBzAGgA",
            'bash -c "git commit -m \\"Add\\""',
            "git -c alias.s=stash s",
            "git --config-env=alias.s=X s",
            "GIT stash",
            "if ($x) { git stash }",
        ]:
            with self.subTest(command=command):
                self.assertTrue(self.refused(command))

    def test_still_allows_text_that_mentions_git(self):
        for command in [
            "command -v git",
            "bash -c 'echo git stash'",
            'cmd /c echo "git stash"',
            "xargs echo git stash",
            "git -c core.pager=cat log",
            "git branch -f shop-1-x main",
            "git commit --fixup HEAD",
        ]:
            with self.subTest(command=command):
                self.assertFalse(self.refused(command))

    def test_refuses_mirror_and_deleting_or_moving_main(self):
        for command in [
            "git push --mirror origin",
            "git push origin --delete refs/heads/main",
            "git push -d origin main",
            "git update-ref -d refs/heads/main",
            "git update-ref -d main",
            "git branch -f main HEAD~1",
            "git branch --force main origin/main",
            "git branch -M main",
        ]:
            with self.subTest(command=command):
                self.assertTrue(self.refused(command))

    def test_commit_message_from_heredoc_or_file(self):
        self.assertTrue(self.refused("git commit -F - <<'EOF'\nAdd a thing\nEOF"))
        self.assertTrue(self.refused("git commit --file=- <<EOF\n\nAdd\nEOF\ngit status"))
        self.assertFalse(self.refused("git commit -F - <<'EOF'\n[SHOP-1] x\n\nBody\nEOF"))
        files = {"good.txt": "\n[SHOP-2] Add\n", "bad.txt": "Add\n"}
        read = lambda _folder, path: files.get(path)  # noqa: E731
        self.assertIsNotNone(check("git commit -F bad.txt", "SHOP", read_file=read))
        self.assertIsNone(check("git commit -F good.txt", "SHOP", read_file=read))
        self.assertIsNone(check("git commit -F missing.txt", "SHOP", read_file=read))

    def test_discarding_changes_refused_only_in_the_main_folder(self):
        commands = [
            "git reset --hard origin/main",
            "git clean -fd",
            "git clean --force",
            "git checkout -- .",
            "git checkout .",
            "git restore .",
            "git restore src/a.py",
        ]
        for command in commands:
            with self.subTest(command=command):
                self.assertIsNotNone(check(command, "SHOP", lambda _f: True))
                self.assertIsNone(check(command, "SHOP", lambda _f: False))
        for command in ["git clean -fn", "git restore --staged .", "git reset --soft HEAD~1",
                        "git checkout main"]:
            with self.subTest(command=command):
                self.assertIsNone(check(command, "SHOP", lambda _f: True))

    def test_no_key_skips_the_commit_check(self):
        self.assertIsNone(check('git commit -m "Add"', ""))

    def test_dash_c_uses_that_repositorys_settings(self):
        keys = {None: "SHOP", "../other": None}
        key_for = keys.get
        self.assertIsNone(check('git -C ../other commit -m "Add"', key_for))
        self.assertIsNone(check("git -C ../other stash", key_for))
        self.assertIsNotNone(check('git commit -m "Add"', key_for))


class IntegrationBranchGuardTest(unittest.TestCase):
    """A project whose agents merge into develop; main changes only by the owner."""

    def reason(self, command, integration="develop"):
        return check(command, "SHOP", integration_for=integration)

    def test_refuses_pushes_that_update_main(self):
        for command in [
            "git push origin HEAD:main",
            "git push origin main",
            "git push origin refs/heads/main",
            "git push origin HEAD:refs/heads/main",
            "git push origin develop:main",
            "git push origin x:refs/heads/main",
            "git push -u origin feature:main",
            "git push origin --all",
            "git push --branches origin",
            "git push origin HEAD:develop main",
            'bash -c "git push origin HEAD:main"',
        ]:
            with self.subTest(command=command):
                reason = self.reason(command)
                self.assertIsNotNone(reason)
                self.assertIn("main", reason)

    def test_main_reason_names_the_integration_branch(self):
        reason = self.reason("git push origin HEAD:main")
        self.assertIn("owner's manual merge", reason)
        self.assertIn("HEAD:develop", reason)

    def test_protects_the_integration_branch(self):
        for command in [
            "git push origin :develop",
            "git push origin :refs/heads/develop",
            "git push origin --delete develop",
            "git push -d origin develop",
            "git push --force origin HEAD:develop",
            "git push origin +HEAD:develop",
            "git branch -D develop",
            "git branch -d develop",
            "git branch --delete develop",
            "git branch -f develop HEAD~1",
            "git branch -M develop",
            "git branch -m other -M develop",
            "git update-ref -d refs/heads/develop",
            "git update-ref refs/heads/develop HEAD~1",
            "git update-ref refs/heads/main HEAD~1",
            "git push origin :main",
            "git push origin --delete main",
            "git branch -f main HEAD~1",
        ]:
            with self.subTest(command=command):
                self.assertIsNotNone(self.reason(command))

    def test_messages_name_the_integration_branch(self):
        self.assertIn("origin/develop", self.reason("git push --force origin HEAD:develop"))
        self.assertIn("origin/develop", self.reason("git branch -D feature-x"))
        self.assertIn("Never delete develop", self.reason("git push origin :develop"))

    def test_allows_the_workflow_commands(self):
        for command in [
            "git push origin HEAD:develop",
            "git push origin HEAD:refs/heads/develop",
            "git push origin shop-12-map",
            "git push -u origin HEAD",
            "git push origin --delete shop-12-map",
            "git fetch origin main",
            "git rebase origin/develop",
            "git checkout main",
            "git branch -u origin/develop shop-12-map",
            "git branch -d shop-12-map",
            "git branch -D shop-12-map",
            "git worktree add -b shop-12-map ../x-12 origin/develop",
        ]:
            with self.subTest(command=command):
                self.assertIsNone(self.reason(command))

    def test_without_the_setting_main_stays_the_integration_branch(self):
        for command in ["git push origin HEAD:main", "git push origin main",
                        "git push origin --all", "git push origin HEAD:develop",
                        "git branch -d develop"]:
            with self.subTest(command=command):
                self.assertIsNone(self.reason(command, integration=None))
        reason = self.reason("git push --force origin HEAD:main", integration=None)
        self.assertIn("origin/main", reason)
        self.assertIsNotNone(self.reason("git push origin :main", integration=None))
        self.assertIsNotNone(self.reason("git branch -d main", integration=None))


class HookProcessTest(unittest.TestCase):
    """Runs the hook scripts as Claude Code does: JSON on stdin."""

    def setUp(self):
        self.folder = tempfile.mkdtemp()
        os.mkdir(os.path.join(self.folder, ".git"))
        self.sub = os.path.join(self.folder, "src")
        os.mkdir(self.sub)

    def run_hook(self, name, event):
        return subprocess.run(
            [sys.executable, os.path.join(HOOKS, name)],
            input=json.dumps(event), capture_output=True, text=True, check=False,
        )

    def write_agents(self, text):
        with open(os.path.join(self.folder, "AGENTS.md"), "w", encoding="utf-8") as handle:
            handle.write(text)

    def test_guard_blocks_only_in_projects_that_use_the_workflow(self):
        event = {"cwd": self.sub, "tool_name": "Bash", "tool_input": {"command": "git stash"}}
        self.assertEqual(self.run_hook("guard_git.py", event).returncode, 0)
        self.write_agents(AGENTS)
        result = self.run_hook("guard_git.py", event)
        self.assertEqual(result.returncode, 2)
        self.assertIn("stash", result.stderr)

    def guard(self, command, cwd=None, tool="Bash", field="command"):
        event = {"cwd": cwd or self.sub, "tool_name": tool, "tool_input": {field: command}}
        return self.run_hook("guard_git.py", event)

    def test_guard_reads_other_terminal_tools(self):
        self.write_agents(AGENTS)
        result = self.guard("git stash", tool="mcp__terminal__run_in_terminal")
        self.assertEqual(result.returncode, 2)
        self.assertEqual(self.guard("git stash", field="cmd").returncode, 2)

    def test_guard_survives_agents_md_that_is_not_utf8(self):
        with open(os.path.join(self.folder, "AGENTS.md"), "wb") as handle:
            handle.write(b"\xef\xbb\xbf" + AGENTS.replace("Sam", "S\u00e4m").encode("cp1252"))
        self.assertEqual(self.guard("git stash").returncode, 2)

    def test_dash_c_folder_in_git_bash_form_and_unknown_folder(self):
        self.write_agents(AGENTS)
        if os.name == "nt":
            drive, rest = os.path.splitdrive(self.folder)
            bash_path = "/" + drive[0].lower() + rest.replace("\\", "/")
            outside = tempfile.mkdtemp()
            self.assertEqual(self.guard('git -C "%s" stash' % bash_path, cwd=outside).returncode, 2)
        self.assertEqual(self.guard("git -C does/not/exist stash").returncode, 2)

    def test_commit_message_file_is_read(self):
        self.write_agents(AGENTS)
        with open(os.path.join(self.sub, "msg.txt"), "w", encoding="utf-8") as handle:
            handle.write("Add a thing\n")
        self.assertEqual(self.guard("git commit -F msg.txt").returncode, 2)
        self.assertEqual(self.guard("git commit -F gone.txt").returncode, 0)

    def test_discarding_changes_depends_on_main_folder_or_worktree(self):
        self.write_agents(AGENTS)
        self.assertEqual(self.guard("git reset --hard").returncode, 2)
        worktree = tempfile.mkdtemp()
        with open(os.path.join(worktree, ".git"), "w", encoding="utf-8") as handle:
            handle.write("gitdir: elsewhere\n")
        with open(os.path.join(worktree, "AGENTS.md"), "w", encoding="utf-8") as handle:
            handle.write(AGENTS)
        self.assertEqual(self.guard("git reset --hard", cwd=worktree).returncode, 0)
        self.assertEqual(self.guard("git stash", cwd=worktree).returncode, 2)

    def test_session_start_prints_rules_only_when_on(self):
        event = {"cwd": self.sub, "hook_event_name": "SessionStart"}
        self.assertEqual(self.run_hook("session_start.py", event).stdout, "")
        self.write_agents(AGENTS)
        out = self.run_hook("session_start.py", event).stdout
        self.assertIn("[SHOP-<number>]", out)
        self.assertIn("Owner: Sam", out)
        self.assertNotIn("lack", out)

    def test_guard_reads_the_integration_branch_setting(self):
        self.write_agents(AGENTS)
        self.assertEqual(self.guard("git push origin HEAD:main").returncode, 0)
        self.write_agents(AGENTS.replace("- No-test-run", "- Integration branch: `develop`\n- No-test-run"))
        result = self.guard("git push origin HEAD:main")
        self.assertEqual(result.returncode, 2)
        self.assertIn("push to develop", result.stderr.lower())
        self.assertEqual(self.guard("git push origin HEAD:develop").returncode, 0)
        self.assertEqual(self.guard("git push origin --delete develop").returncode, 2)

    def test_session_start_explains_the_build_queue(self):
        self.write_agents(AGENTS)
        out = self.run_hook("session_start.py", {"cwd": self.folder}).stdout
        self.assertIn("exit code 75", out)
        self.assertIn(os.path.join(HOOKS, "work_choices.py"), out)
        self.assertIn("`model: haiku`", out)
        self.assertIn("alone doesn't make an item hard", out)
        self.assertIn("Don't start it again", out)

    def test_session_start_explains_papercrane_only_where_it_is_installed(self):
        self.write_agents(AGENTS)
        event = {"cwd": self.folder}
        local = tempfile.mkdtemp()
        nowhere = {"LOCALAPPDATA": local, "PATH": ""}
        with mock.patch.dict(os.environ, nowhere):
            self.assertNotIn("PAPERCRANE_FRESH", self.run_hook("session_start.py", event).stdout)
            program = os.path.join(local, "papercrane", "bin", "papercrane.exe")
            os.makedirs(os.path.dirname(program))
            open(program, "w").close()
            out = self.run_hook("session_start.py", event).stdout
        self.assertIn("PAPERCRANE_FRESH=1", out)
        self.assertIn("PAPERCRANE_QUIET=1", out)
        self.assertIn('"%s" status' % program.replace("\\", "/"), out)

    def test_session_start_names_the_integration_branch(self):
        event = {"cwd": self.folder}
        self.write_agents(AGENTS)
        out = self.run_hook("session_start.py", event).stdout
        self.assertIn("pushing HEAD:main", out)
        self.assertNotIn("integration branch is", out)
        self.write_agents(AGENTS.replace("- No-test-run", "- Integration branch: `develop`\n- No-test-run"))
        out = self.run_hook("session_start.py", event).stdout
        self.assertIn("origin/develop", out)
        self.assertIn("pushing HEAD:develop", out)
        self.assertIn("Never push to main", out)
        self.assertNotIn("origin/main", out)

    def test_session_start_explains_the_merge_train_only_when_on(self):
        event = {"cwd": self.folder}
        self.write_agents(AGENTS)
        without = self.run_hook("session_start.py", event).stdout
        self.assertNotIn("train", without.lower())
        for value in ("off", "maybe"):
            self.write_agents(AGENTS.replace("- No-test-run", "- Merge train: %s\n- No-test-run" % value))
            self.assertEqual(self.run_hook("session_start.py", event).stdout, without)
        self.write_agents(AGENTS.replace("- No-test-run", "- Merge train: on\n- No-test-run"))
        out = self.run_hook("session_start.py", event).stdout
        self.assertIn("Merge train: on", out)
        self.assertIn(os.path.join(HOOKS, "train_state.py"), out)
        self.assertIn("don't push to main", out)

    def test_session_start_names_missing_settings(self):
        self.write_agents("## Workflow settings\n\n- Owner: Sam\n")
        out = self.run_hook("session_start.py", {"cwd": self.folder}).stdout
        self.assertIn("lack: Plane project, Test command", out)

    def test_session_start_names_strata_only_when_on(self):
        event = {"cwd": self.folder}
        local = tempfile.mkdtemp()
        program = os.path.join(local, "papercrane", "bin", "papercrane.exe")
        os.makedirs(os.path.dirname(program))
        here = mock.patch.dict(os.environ, {"LOCALAPPDATA": local, "PATH": ""})
        here.start()
        self.addCleanup(here.stop)
        self.write_agents(AGENTS.replace("- No-test-run", "- Strata delegation: smart\n- No-test-run"))
        self.assertIn("isn't installed here", self.run_hook("session_start.py", event).stdout)
        open(program, "w").close()
        runner = '"%s" agent check | run' % program.replace("\\", "/")
        self.write_agents(AGENTS)
        self.assertNotIn(runner, self.run_hook("session_start.py", event).stdout)
        self.write_agents(AGENTS.replace("- No-test-run", "- Strata delegation: smart\n- No-test-run"))
        out = self.run_hook("session_start.py", event).stdout
        self.assertIn("Strata delegation: smart", out)
        self.assertIn("delegate-to-strata", out)
        self.assertIn(runner, out)
        self.assertNotIn("--allow:", out)
        self.write_agents(AGENTS.replace(
            "- No-test-run",
            "- Strata delegation: smart\n- Strata commands: `npm run lint`\n- No-test-run"))
        out = self.run_hook("session_start.py", event).stdout
        self.assertIn('Pass each Strata command as --allow: "npm run lint"', out)
        self.write_agents(AGENTS.replace("- No-test-run", "- Strata delegation: always\n- No-test-run"))
        out = self.run_hook("session_start.py", event).stdout
        self.assertIn("Strata delegation: off", out)
        self.assertIn("not a known value", out)
        self.assertNotIn(runner, out)


if __name__ == "__main__":
    unittest.main()
