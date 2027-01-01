# Delegating coding to Strata

Date: 2026-12-04. Status: built. Since then the runner script has become a job in the queue: see
"Agents on Strata" in the [design of the queue](queue.md). What to delegate, and who checks it, is still as
described here.

## Intent

Claude stays in charge of every work item. The local Strata model (Qwen) writes the
code, using the tool calls it needs for that.

## Goals

- A Claude item session can hand the coding of an item to Strata and get the result
  back in the same session.
- Claude keeps the process: Plane, the worktree, checking, review, commit, merge.

## Non-goals

- Strata in the desktop app's model picker.
- Strata running a whole item, or talking to Plane.
- Running several Strata workers at once.

## Approaches

| Approach | Trade-off | Verdict |
| --- | --- | --- |
| A. Strata codes inside a Claude-run item | Claude still spends tokens on the brief, checks and review | **Picked by the owner** |
| B. Strata owns the whole item | Fewest Claude tokens, but Strata needs Plane and must follow a long process | Rejected: Claude is to remain the master |
| C. Claude asks Strata for snippets and applies them | Simple, but Claude still implements | Rejected |

## What was tested on this computer

Tested on 2026-12-04 with the `claude-strata` launcher (headless Claude Code CLI
against Strata):

- Reading a file and answering worked.
- `WebFetch` on a known address worked, but that run took about three minutes.
- `WebSearch` returned no results.
- In the `WebFetch` run Strata also did work nobody asked for (it started a code
  review) and reported a proxy address that the recorded tool calls do not contain.
- Not tested: editing code, running tests, a real work item.

## Design

### Parts

- A runner script in this plugin that starts the headless CLI against Strata in a
  given worktree with a given brief, and prints a result Claude can read.
- A `delegate-to-strata` skill: when to delegate, how to write the brief, how to
  check the result.
- A project setting in AGENTS.md's "Workflow settings", `Strata delegation`, with
  three values. Without the setting it is `off`.

| Value | What happens |
| --- | --- |
| `off` | Nothing changes. |
| `smart` | Claude judges each item and each piece of it, and sends to Strata what Strata is likely to get right. |
| `strata-first` | Every easy or medium item's coding goes to Strata. Hard items stay with Claude, but Claude may still send Strata the clear-cut pieces. |

In every mode Claude still checks, reviews and merges, and still takes over after
two failed attempts. The modes only decide who writes the code.

### Deciding and splitting

The goal is to spend fewer Claude tokens without lowering quality. A brief that
fails twice costs more than Claude doing the work, so the skill sends Strata work it
is likely to get right on the first or second try:

- A good Strata task has a clear spec, a known place in the code, and a test that
  shows when it is done.
- Claude keeps design choices, unclear bugs, and changes whose correctness tests
  cannot show (concurrency, security, migrations).
- When an item is too big or too vague for one brief, Claude splits the coding into
  smaller briefs, each with its own files and test, and runs them one after another.
  A hard item can be split this way too: Claude makes the design decisions and
  sends Strata the parts that are then clear-cut.
- A brief should fit comfortably in Strata's context: the files it must read plus
  the work, well under its 131K-token window.
- When a piece fails twice, Claude does that piece itself and carries on with the
  rest.
- The finishing comment records which pieces Strata wrote, which failed, and which
  Claude did, so the routing can be tuned over time.

### Flow

1. The item session does `pick-up-item` as now.
2. If delegation is on, it decides what to send to Strata (above) and writes a brief
   for each piece: the task, its "Done when", the files, the test command, and any
   research it did.
3. It runs the runner for each piece in turn. Strata edits files and runs the tests.
4. Claude reads the diff, runs the tests itself, and sends it to `review-work`.
5. Claude commits, merges and updates Plane. The finishing comment says Strata wrote
   the code.

### What Strata may do

| Tool | Allowed |
| --- | --- |
| Read, Glob, Grep | Yes |
| Edit, Write | Inside the worktree |
| Shell | The project's test command only |
| WebFetch | Only the domains Claude names in the brief |
| Web search | No. Claude searches and puts the findings in the brief |
| Skills, agents, MCP servers, Plane | No |
| git commit, push, merge | No |

The runner offers Strata only these tools, so it cannot wander into other work.

**This is not a sandbox.** The test command runs code Strata wrote, with the owner's
rights, and without asking. A fetched page could also try to steer Strata. Limiting
the domains lowers that risk but does not remove it.

### When it goes wrong

- Strata is not running: Claude does the item and says so.
- Tests or review fail: Claude sends Strata the failure once more. After two failed
  attempts, Claude takes the item over.
- A run has no time limit, unless Claude gives one. Running out of it counts as a failed
  attempt.
- Another run is already going: the new one waits in the queue.
- Strata changed files outside the brief: Claude reviews and reverts what does not
  belong.

## Checking that it works

- Tests for the runner with a stand-in for the CLI: tool limits, timeout, one run at
  a time, Strata not running.
- Before it is turned on for real work: one small real item, with the time taken and
  the review findings reported to the owner.

## Left to the builder

Script layout, the result format, and the wording of the skill.
