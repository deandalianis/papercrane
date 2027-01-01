# papercrane

[![Tests](https://github.com/deandalianis/papercrane/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/deandalianis/papercrane/actions/workflows/test.yml)
[![Latest release](https://img.shields.io/github/v/release/deandalianis/papercrane)](https://github.com/deandalianis/papercrane/releases/latest)

**Run many Claude Code agents on one PC without them getting in each other's way.**

One agent is easy. With ten, they edit the same files, push over each other, and start ten
test runs at once until the PC stops responding. papercrane has two parts that solve this. Use
both, or just one:

- **The queue** puts every build and test of every agent in one line, with one CPU and RAM
  budget for the whole PC. Agents keep typing their normal commands.
- **The workflow** is a Claude Code plugin. Each agent takes one work item, works in a
  Git worktree of its own, has its code reviewed by a fresh agent and merges safely.

![Running and waiting builds of three projects, and an agent with its own tests](docs/images/jobs.jpg)

## The queue

- **Nothing to remember.** A Claude Code hook recognizes heavy commands such as
  `gradlew build`, `npm test` or `cargo test`, and queues them. Light ones run at once.
- **Gets out of your way.** While you use a demanding app, such as Blender or a video
  editor, builds keep to a few cores. When you leave the PC, builds may use nearly all of it.
- **Short answers.** When a build fails, the agent gets the failed tests and their errors, not
  thousands of lines of log. That saves tokens.
- **No repeated work.** A check that already passed on the same code isn't run again. Tests
  that fail and then pass on the same code are reported as flaky.
- **Benchmarks run alone**, while nobody uses the PC.
- **Local agents.** With [Strata](https://github.com/Niko1221/Strata), a local model server,
  a chat can hand pieces of coding to an agent on your own graphics card. It runs as a
  job like any other.

![The budget of cores and RAM, and what running builds use of it](docs/images/budget.jpg)

If the queue ever breaks, builds run without it. [All about the queue](docs/queue.md)

## The workflow

```mermaid
flowchart LR
  A[Plane item] --> B[Own branch<br>and worktree] --> C[Code and tests] --> D[Review by a<br>fresh agent] --> E[Rebase, test,<br>push] --> F[Done and<br>cleaned up]
```

- Work is tracked as items in [Plane](https://plane.so), so chats know what others are doing.
- A coordinator chat can run several items side by side, pause them and resume them.
- A merge train merges all finished branches together and runs the full tests once.
- You choose the model and effort for easy, medium and hard items, and how many run at once.
- A Git guard refuses forced pushes, `git stash` and other commands that hurt parallel work.

It is opinionated: no pull requests, and agents push to your main branch, or to another one
that you name. [All about the workflow](docs/workflow.md)

**Contents:** [Install](#install) · [Use the queue](#use-the-queue) ·
[Use the workflow](#use-the-workflow) · [Settings](#settings) ·
[Update and remove](#update-and-remove) · [Problems](#problems)

## Install

### 1. Get what it needs

| For | You need |
| --- | --- |
| Both parts | Windows 10 or 11, [Claude Code](https://claude.com/claude-code), Git |
| The queue | Nothing else. With [Go](https://go.dev/dl/) 1.26 or newer, the setup builds the program from the code instead of downloading it. |
| The workflow | Python 3, and a [Plane](https://plane.so) workspace, where the work items live |

### 2. Run the setup

In PowerShell:

```powershell
git clone https://github.com/deandalianis/papercrane
cd papercrane
powershell -ExecutionPolicy Bypass -File setup.ps1
```

The script first checks what is missing and says how to get it. Then it installs both parts, and
asks whether to queue the builds of all your projects and whether to start with Windows.

| Option | What it does |
| --- | --- |
| `-Check` | only looks, and changes nothing |
| `-Only queue` | installs just the queue |
| `-Only plugin` | installs just the workflow |
| `-Download` | downloads the ready-made `papercrane.exe`, even if you have Go |

#### Other ways to install

**From inside Claude Code.** These two lines install **only the workflow**, not the queue, because
a plugin can't install a program on your PC:

```
/plugin marketplace add deandalianis/papercrane
/plugin install papercrane@papercrane
```

They also bring the setup script along. To add the queue, run this in PowerShell:

```powershell
powershell -ExecutionPolicy Bypass -File "$HOME\.claude\plugins\marketplaces\papercrane\setup.ps1" -Only queue
```

**Just the program.** Download `papercrane.exe` from the
[latest release](https://github.com/deandalianis/papercrane/releases/latest) and open it. It asks the
same questions as the setup script. GitHub builds the file from the code of that version, but it
isn't signed, so Windows may say "Windows protected your PC". Choose **More info**, then **Run
anyway**. To check the file first, compare this with `papercrane.exe.sha256` on the same page:

```powershell
Get-FileHash papercrane.exe
```

### 3. Connect Plane (only for the workflow)

Add Plane's MCP server under the name `plane`, because the skills look for that name:

```powershell
claude mcp add --scope user --transport http plane https://mcp.plane.so/http/mcp
```

If PowerShell doesn't know `claude`, install the
[Claude Code CLI](https://code.claude.com/docs/en/setup) first. The desktop app alone doesn't add it.

Then type `/mcp` in a Claude Code session and sign in to Plane. For a Plane server of your own, or an
API key, see [Plane's instructions](https://github.com/makeplane/plane-mcp-server#readme).

### 4. Restart and check

Restart your Claude Code sessions, so that they load the hook and the plugin. Then, in a new
terminal:

```powershell
papercrane doctor
```

It lists what works, and how to fix what doesn't.

## Use the queue

**You don't have to do anything.** Work with Claude as before. When an agent runs a heavy
command, such as `npm test`, a hook sends it through the queue:

1. The job waits until its cores and RAM fit in the budget.
2. It runs in the agent's own folder, and the agent waits for it.
3. The agent gets the result: the normal output if it passed, or the failed tests and their
   errors if it didn't.

To see what the queue does with a command, without running it:

```powershell
papercrane check "npm run build"
```

### Watch and steer it

`papercrane ui`, or papercrane in the Start menu, opens the status page. There you can:

- see what runs, what waits and why, and about when it starts
- open a job's log while it runs. The log of a failed job opens at its first error.
- start a waiting job next, hold it or cancel it
- pause everything or one project: **Pause** stops running builds where they are, **Drain and
  pause** lets them finish first. [What each one does](docs/queue.md#two-ways-to-pause)
- drag the sliders to change how many cores and how much RAM builds may use
- see under **Week** which builds took the most time and what failed most

The same from a terminal:

| You want to | Command |
| --- | --- |
| See the queue | `papercrane status` |
| Run job 12 next, or stop it | `papercrane bump 12`, `papercrane cancel 12` |
| Read its log | `papercrane log 12` |
| Pause all builds for an hour | `papercrane pause 1h`, and `papercrane resume` to end it sooner |
| Let running builds finish and start no new ones | `papercrane pause --drain` |
| Change the budget | `papercrane budget --cpu 10 --ram 32 --free 6` |
| Queue a command of your own | `papercrane run -- npm test` |

Commands that you type in your own terminal aren't queued, unless you use `papercrane run`.

### The budget

In **auto** mode, papercrane picks one of three budgets by what you do:

| You are | Builds get, unless you change it |
| --- | --- |
| using the PC | three quarters of the cores and half the RAM |
| using a demanding app, such as Blender or a game | a sixth of the cores and a fifth of the RAM |
| away for 10 minutes, or the PC is locked | all cores but one and three quarters of the RAM |

Choose **manual** at the top of the page to keep to one budget.

### Words an agent can put in front

You can ask Claude for these in plain words, for example "run that test first":

| In front of a command | What happens |
| --- | --- |
| `PAPERCRANE_FIRST=1` | it goes ahead of other waiting jobs |
| `PAPERCRANE_FRESH=1` | it really runs, even if it already passed on the same code |
| `PAPERCRANE_QUIET=1` | it is a benchmark: it waits until you are away, and runs alone |

### A script that it doesn't know

papercrane knows the common build tools. For a script of your own, put a `.papercrane.json` in the project:

```json
{
  "rules": [
    { "name": "full-check", "match": "^check-all\\b", "cpu": 4, "ram_gb": 6 }
  ]
}
```

More about all of this is in [the queue's guide](docs/queue.md).

## Use the workflow

### Set up a project, once

Open a Claude Code session in the project and say:

> Set up this project for the agent workflow.

Claude looks at the project and asks what it can't find out, such as the Plane project and the test
command. It then adds a "Workflow settings" section to the project's `AGENTS.md`:

```markdown
## Workflow settings

- Owner: Sam
- Plane project: SHOP
- Test command: `npm test`
- No-test-run files: `*.md`
- Shared files: `AGENTS.md`, `README.md`
```

Projects without this section aren't affected by the workflow.

### Work with it

You steer everything by talking to Claude. `SHOP-12` stands for a work item in Plane.

| You want to | Say |
| --- | --- |
| Plan work | *Plan a coupon field at checkout in Plane.* |
| Have one item done | *Do SHOP-12.* or *Pick up the next item.* |
| Have several done at once | *Coordinate SHOP-12, SHOP-14 and SHOP-15.* |
| Have it go on by itself | *Coordinate this project and keep going.* |
| Stop for now | *Pause all work.* or *Pause SHOP-12.* |
| Go on | *Resume.* |
| Clean up | *Archive the finished sessions.* |

**A first run, step by step**

1. *"Plan a coupon field at checkout in Plane."* Claude writes one or more items. Each says what to
   do, when it is done, and how hard it is. Read them, and have Claude change what you don't like.
2. *"Do SHOP-12."* Claude moves the item to In Progress, makes a branch and a worktree
   next to your project folder, and writes the code there. Your own folder stays as it is.
3. Claude runs the tests, and a fresh agent that didn't write the code reviews it.
4. Claude rebases, tests again when needed, and pushes to your main branch.
5. The item moves to Done with a comment about what changed, and the worktree is removed.

Claude asks you when a decision is yours. It doesn't ask before it pushes finished work: telling it to
do the item is the go-ahead. If you don't want agents on `main`, name another branch with
`- Integration branch: develop`.

**Several items at once.** A chat that coordinates starts one session per item, so this needs
the Claude desktop app. It picks items that don't wait for each other, starts them, tells you
when one has a question, and cleans up. You can open each session and talk to it directly.

### Options for a project

Add these lines to its Workflow settings:

| Line | What it does |
| --- | --- |
| `- Merge train: on` | finished branches are merged together, with one full test run for all |
| `- Integration branch: develop` | agents push there, and never to `main` |
| `- Strata delegation: smart` | Claude hands suitable pieces of coding to a local model |
| `- Hard items: Opus, xhigh` | this project's own model and effort. Also for `Easy items` and `Medium items` |
| `- Items at once: 3` | most items at once in this project |

[The workflow's guide](docs/workflow.md) explains each of them, and every skill.

## Settings

The settings are on the status page, under **Settings**:

- **Budgets** for using the PC, using a demanding app and being away, and which apps are demanding
- **Projects** whose builds are queued
- **Claude sessions:** which model and effort easy, medium and hard items start with, how many
  run at once, and whether a coordinator may change a rating
- **Local agents:** how many run at the same time
- **Starting with Windows**, notifications, and skipping checks that already passed

Changes apply at once. [All settings](docs/queue.md#settings)

## Update and remove

To update the queue, run this in the folder you cloned. Running builds finish first:

```powershell
git pull
powershell -ExecutionPolicy Bypass -File setup.ps1 -Only queue
```

To update the workflow, type `/plugin marketplace update papercrane` in a Claude Code session, or
have it update by itself: type `/plugin`, open Marketplaces, choose papercrane and turn on auto-update.

<details>
<summary>Turn on auto-update in the settings file instead</summary>

Add this to `~/.claude/settings.json`:

```json
"extraKnownMarketplaces": {
  "papercrane": {
    "source": { "source": "github", "repo": "deandalianis/papercrane" },
    "autoUpdate": true
  }
},
"enabledPlugins": { "papercrane@papercrane": true }
```

</details>

To remove the queue:

```powershell
papercrane uninstall
papercrane stop
```

Then delete `%LOCALAPPDATA%\papercrane`. To remove the workflow, type
`/plugin uninstall papercrane@papercrane` in a Claude Code session.

## Problems

| What you see | What to do |
| --- | --- |
| Something doesn't work | `papercrane doctor` says what and how to fix it |
| Builds aren't queued | `papercrane check "the command"`, then restart the session |
| A job waits for a long time | the status page shows the reason. Raise the budget, or choose "Run next" |
| "still waiting" or "still running", exit code 75 | the job hasn't failed. Claude runs the `wait` command that it prints |
| Claude doesn't know the workflow | check that `AGENTS.md` has the "Workflow settings" section, and restart the session |
| Claude can't find Plane | type `/mcp` and see whether `plane` is connected |

## Good to know

- **Windows first.** The queue compiles on Linux and macOS, but there it can't limit CPU and
  RAM, notice demanding apps, or start at sign-in, and it isn't tested regularly.
- **Not a security boundary.** The queue and the Git guard prevent accidents. They don't stop
  an agent that means harm. Agents run with your rights.
- **Everything stays on your PC.** The queue listens on 127.0.0.1 only and sends nothing
  anywhere.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Why things are the way they are is in
[docs/design](docs/design).

## License

[GPL-3.0](LICENSE). You may use, change and share papercrane. If you distribute a changed version, its
source must be available under the same license.
