# Update flow plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox syntax.

**Goal:** Ask before an update, pause all running chats, update, and resume them.

**Architecture:** `hooks/update_flow.py` (state and commands), `hooks/update_offer.py` (notice),
`skills/update-workflow/SKILL.md` (what the chat does).

**Tech stack:** Python 3 standard library, unittest.

**Spec:** `docs/superpowers/specs/2027-01-01-update-flow-design.md`

## Global constraints

- Hooks never block a prompt: errors go to stderr and the exit code is 0.
- State is written in one step under a lock (`pause_state._locked`, `_save`).
- Nothing is printed in a project without "Workflow settings".

## Review focus

- The owner had paused a project before the update: it stays paused.
- The owner pauses the project again during the update: it stays paused.
- A chat stops without recording where: it is still resumed, and reported.
- The app wasn't restarted when the task runs: nothing is resumed yet.
- No network, no Go, no `claude.exe`, or a broken state file: a clear message, no crash.

## Tasks

- [x] **1. State.** `begin(chats, parts, driver) -> run`, `stopped(chat, where, item)`,
  `resume_projects()`, `next_chats(count)`, `mark(chat, state)`, `finish()`.
  Tests: `tests/test_update_flow.py`, with two real repositories.
- [x] **2. Versions and notice.** `check(force)`, `answer(choice)`, `offer_text(cwd)`.
  Tests: a local Git repository as the marketplace.
- [x] **3. Install.** `install_buildq(source)`, `install_plugin()`, each with a check and a way
  back. Tests: fake programs.
- [x] **4. Restart check.** `app_instance()`, `restarted()`.
- [x] **5. Skill, `pause-work`, rules, README, version 0.8.0.** `tests/test_skills.py` passes.
