# The queue

One queue and one CPU and RAM budget for all the builds that Claude Code agents
start on this PC.

## Set up on Windows

In PowerShell, in the folder of this repository:

```powershell
powershell -ExecutionPolicy Bypass -File setup.ps1 -Only queue
```

With [Go](https://go.dev/dl/) 1.26 or newer this builds papercrane from the code. Without Go it
downloads the same version from the [Releases page](https://github.com/deandalianis/papercrane/releases)
and checks its checksum. Then it opens the guided setup. If you already have a `papercrane.exe`,
double-click it or run `.\papercrane.exe setup`. Setup:

- asks whether to queue the builds of all projects, and whether to start with Windows
- checks that limits and measuring work on this PC
- copies the program to `%LOCALAPPDATA%\papercrane\bin` and adds that folder to your PATH
- adds one hook to `%USERPROFILE%\.claude\settings.json`, and keeps a backup next to it
- starts the service, adds the status page to the Start menu and opens it

Then restart your Claude Code sessions.

To begin with one project, answer no to the first question and turn it on in a new
terminal. All its git worktrees are included:

```powershell
papercrane enable D:\path\to\project
```

Later, turn on more projects, a parent folder, or everything with `papercrane enable --all`.

`papercrane install` does only the copying, the hook and the service, without questions.

### Starting with Windows

The service starts with the first build by itself. To have it running from the moment you
sign in, use `papercrane startup on`, or the switch on the status page under Settings. It is a
shortcut in the Startup folder, so Task Manager lists it too, under Startup apps, and turning it off there works as well.
`papercrane startup off` removes it.

## Everyday use

| You want to | Command |
|---|---|
| See the queue | `papercrane ui` or `papercrane status` |
| Set the overall limit | `papercrane budget --cpu 10 --ram 32 --free 6` |
| Fix the budget yourself | `papercrane mode manual`, then `papercrane mode auto` |
| Pause all builds for an hour | `papercrane pause 1h` |
| Pause them until you say so | `papercrane pause`, then `papercrane resume` |
| Let running builds finish and start no new ones | `papercrane pause --drain` |
| Pause one project | `papercrane pause --project`, then `papercrane resume --project` in its folder |
| See where the time went | `papercrane week` |
| Find out what is wrong | `papercrane doctor` |
| Run a job next, or stop it | `papercrane bump 12`, `papercrane cancel 12` |
| Give a piece of coding to an agent on Strata | `papercrane agent run --brief brief.md --test "npm test"` |
| Queue something yourself | `papercrane run -- gradlew build` |
| See how a command is treated | `papercrane check "npm run build"` |

The budget covers all builds together. The CPU limit applies at once, also to
running builds. The RAM limit holds back new builds.

After its first minute, a build counts for the cores it really uses, not for all it
reserved, so more builds can run at once. If several get busy together, they share the
budget and each gets slower. Of the RAM that running builds reserved but don't use yet,
four fifths count, because they rarely all need the most at once. With `hard_ram_limit`
all of it counts.

Projects take turns. Once a job has waited 10 minutes, only jobs that were bumped or
sent with `PAPERCRANE_FIRST=1` may pass it, unless it is on hold or can't run yet
because its folder is busy or Docker is held back. `papercrane status` lists the queue in order,
with a rough estimate of when a job starts if past runs allow one.

## Two ways to pause

Neither loses any work, and both keep new builds waiting until you resume.

| | What happens to builds that run |
|---|---|
| **Pause** | They stop where they are and use no CPU. When you resume, they carry on. |
| **Drain and pause** | They finish first. |

Good to know about **Pause**:

- A paused build keeps its RAM. If you need that too, drain instead.
- Some builds can't stand still, so they finish: those that run through Docker, local agents on
  Strata with their tests, and builds that measure performance. The queue says so next to them.
- A test that waits for a server or a clock may fail after a long pause. Run it again then.
- Paused builds are lost if you restart the PC. Before a restart, drain.
- The time a build stood still doesn't count towards its time limit or the statistics.

`papercrane install` and updates let paused builds finish first, and then pause the queue again.

## The status page

`papercrane ui` opens it. A question mark next to a title explains it when you point at it.

- The top shows how many cores and how much RAM the running jobs reserve, how much they
  really use, and the budget. Reserved can pass the budget, because not all of it counts.
- Each running job shows its own share, and about how long it still takes if past runs tell.
- Waiting jobs are listed in the order papercrane considers them, with a rough estimate when
  there is one. A small job may pass one that doesn't fit yet. You can group
  waiting and running jobs by project. A reason that most of them share is shown once, on top.
- Every job names the chat that started it. One that used no CPU and printed nothing for 5
  minutes, or runs much longer than it used to, gets a hint. Nothing is stopped for that.
- **Pause** offers [both ways to pause](#two-ways-to-pause), for a while or until you resume,
  for everything or a single project.
- **Week** sums up the last seven days: time by day and project, the builds that took the most
  time, and what failed most.
- The log of a failed job opens at its first error, with its failed tests on top. Next and
  Previous go through the errors, or through what you search for.
- Finished jobs can be searched by project, item, title, chat and command, and filtered by result
  and project. "Failed" also finds failures that a pipe hid and passes that name failed
  tests. All of this covers only the
  latest 100 finished jobs.
- The chart and sliders at the top change the budget that applies right now, and
  Undo takes that back. Point at a block in the chart to see which job it is. The budgets for
  auto mode, demanding apps, projects, models, notifications and repeated checks are under Settings.
- If the service stops, the page turns grey and says when it last had news.

## Auto and manual mode

There are two modes. **Manual** keeps to one budget that you set. **Auto** decides in this
order:

1. while you are away, builds may use nearly the whole PC
2. while you use a demanding app, builds get only a few cores and stay out of its way
3. while you use the PC for anything else, the normal budget applies

Each of these has its own cores, RAM, and RAM to leave free. The status page shows them in
one table.

**Away** starts when the PC is locked, or after 10 minutes without a key press or mouse
movement. While a film or presentation covers the screen, or a demanding app is in front, that takes 3
hours. It ends within a second of your first input. Running builds are slowed down then, but
they keep their RAM. An agent that controls your mouse or keyboard looks like you.

**Demanding apps** need the PC for themselves: 3D, video and CAD programs, games and the like.
Windows keeps a list of full-screen 3D programs, mostly games, and papercrane uses it. Anything in
exclusive full screen counts too. Add your other apps on the status page, such as
`blender.exe`, or leave one out. An app counts as long as it runs, also in the background.

While one runs, all builds together stay on the last few cores, get
the lowest priority, and no Docker job starts. Give it 0 cores to start no new
builds at all. Builds that were already running keep their RAM. The normal budget
returns 30 seconds after the app closes. papercrane only reads the list of running
programs. It never opens or changes the app itself.

`papercrane budget` and the sliders change whichever budget applies at that moment.

## When a build fails

The agent gets the failed tests, their errors and the end of the log instead of
the whole output, and the command that prints the full log. A log of up to 120
lines is shown as it is, and so is the output of a build that passes. The exit
code never changes.

papercrane reads the output of Gradle with JUnit, pytest, unittest, Jest, Vitest,
`node --test`, Cargo, .NET, Go, CTest, Godot and gdUnit4, common compilers, and
scripts that print lines such as `FAILED name`. For anything else it shows the end of
the log.

When a command ends in a filter such as `| tail -20`, papercrane also keeps the full
output, and says so if the filter hides a failure. A filter that stops early, such as
`head`, may itself make a build fail, so there papercrane only mentions the exit code.

A command in the background shows its output as it comes, and the failures again at the
end. A job that takes longer than 9.5 minutes shows its last lines so far; `wait` then
prints the last 200 lines if it passed, or what matters if it failed.

## Checks that already passed

If a test, lint or type check passed in the last two hours and nothing changed,
papercrane shows that result instead of running it again. It compares the commit,
edited and new files, ignored files such as `.env`, installed packages, the
command and the environment. A failure always runs again, also when a pipe such
as `| tail` hides it. Builds, end-to-end and integration tests are never skipped, and
neither are commands with both brackets and a pipe, such as `(npm test | tail -5)`.

It can't see changes outside the project, such as a database. To force a run, put
`PAPERCRANE_FRESH=1` in front. To turn it off, set `reuse_minutes` to 0.

## Flaky checks

If a check fails and later passes on the same code, with the same command and
environment, papercrane calls it flaky. The agent gets one line that names the tests, and
`papercrane status` and the status page list them for two weeks. This also covers a project's own
test command and browser tests, which always run for real.

It doesn't excuse a failure. A failure stays a failure, and a check that failed on
this code runs again every time, even after a pass. A build or a package installed
between the two runs is noticed. Something outside the project is not, such as a
database that wasn't started.

## Job names

The page and `papercrane status` show what a job builds or tests, not the file edits that an
agent put in front of it. If `AGENTS.md` names a Plane project, the item comes first:
"SHOP-14: full tests". It is read from a branch named `<key>-<number>-<name>`, or from
a worktree folder that ends in `-<number>`. The whole command is in the job's log window and in `papercrane status --full`.

## Tell your agents

Add this to your CLAUDE.md or workflow instructions:

> Builds and tests go through a queue. If a command ends with "job N is still
> waiting" or "still running" (exit code 75), it has not failed. Don't start it
> again. Run the `wait` command it prints.

Agents can put these in front of a command:

- `PAPERCRANE_FIRST=1` goes ahead of other waiting jobs, for example before a merge.
- `PAPERCRANE_FRESH=1` runs a check even if it already passed on the same code.
- `PAPERCRANE_QUIET=1` measures performance: see below.

They also work for a script that calls `papercrane run` itself: set them in its environment.
Each `papercrane run` there reads them, but the command that it queues doesn't get them.
`papercrane run -- command` never shows an old result, so it doesn't need `PAPERCRANE_FRESH=1`.

## Performance tests

A speed test next to ten builds measures the builds. Put `PAPERCRANE_QUIET=1` in front of any
command that measures speed (PowerShell: `$env:PAPERCRANE_QUIET=1;` first), or add `"quiet": true`
to its rule. `cargo bench`, `go test -bench`, hyperfine and k6 are recognized by themselves.

Such a run waits until you are away, lets the running builds end and then has the PC to
itself, without a CPU cap or lowered priority. If you come back meanwhile it goes on, but your
own programs go first again. To run it at once, bump it or add `PAPERCRANE_FIRST=1`.
Several of them run one after another. After 30 minutes the other jobs get a turn of 30
minutes. It can wait for hours, so agents should start it in the background.

At the end papercrane says how much of the PC other programs used. Above 15% on average, or
beside a demanding app, it says that the numbers can't be trusted. On NVIDIA cards it also tells if
the graphics card was busy before the run. An old result is never shown again.

Without detection of whether you are away (`away_minutes` 0, or not on Windows), quiet runs
don't wait for it.

## Agents on Strata

[Strata](https://github.com/Niko1221/Strata) runs AI models on your own PC. With a model
loaded there, the queue can start coding agents on it:

```powershell
papercrane agent check
papercrane agent run --brief brief.md --test "npm test" --allow "npm run format"
```

The brief is a text file that says what to do. The agent works in the current folder, or in
the one after `--worktree`. It is the Claude Code CLI, pointed at Strata instead of Claude, so it costs
no Claude tokens. Usually a chat starts it: see [the workflow](workflow.md#agents-on-strata).

- **It is a job.** It waits its turn, shows its log while it works, and can be cancelled. One
  runs at a time. Choose more under Settings if your model can answer several at once.
- **Its builds and tests are jobs too**, in the same budget. They also run while the queue is
  paused, because the agent is already running and needs them to finish.
- **It may do little:** read and edit files in its folder, and run the test command,
  `git status`, `git diff` and each `--allow` command. One that ends in `:*` takes any
  arguments. With `--fetch go.dev` it may read pages of that site.
- **It gets no secrets.** Variables with names such as `GH_TOKEN` or `DB_PASSWORD` are left out. If
  the tests need one, let them read it from a file.
- **No time limit**, unless you add `--minutes`. That also counts the time its tests wait.
- **It never commits.** The last line of its output is JSON with the status, a summary and
  the files it changed. Check them before you use them.

This is not a sandbox. The test command runs code that the agent wrote, with your rights, so it can
read and change more than the agent itself may. A page it fetches could try to steer it.

Strata is expected at `http://127.0.0.1:47831`. Set `STRATA_BASE_URL` for another address.

## Your own commands

papercrane knows Gradle, Maven, npm, pnpm, yarn, bun, Docker, Godot, Blender, Cargo,
.NET, Go, Python tests, Playwright, Cypress and make. It also queues
the script that a project's `AGENTS.md` names as ``- Test command: `...` ``. For
other scripts, add `.papercrane.json` to the project:

```json
{
  "rules": [
    { "name": "full-check", "match": "^check-all\\b", "cpu": 4, "ram_gb": 6 }
  ],
  "skip": ["^npm run lint"]
}
```

Patterns see the command without its path, `.exe`, `.bat`, `.cmd` or `.ps1`, or
variables in front. `cpu` and `ram_gb` are only used until runs are measured: `cpu`
until three commands with this rule passed in the project, `ram_gb` until the same
command passed once. Add
`"check": true` to a rule for tests, to spot flaky ones, or `"reuse": true` if a pass
may also be shown again while nothing changed.

## Settings

`%LOCALAPPDATA%\papercrane\config.json`. Changes apply within a second, except
`port`, which needs a restart.

| Setting | Default | Meaning |
|---|---|---|
| `cpu`, `ram_gb` | 75% of cores, 50% of RAM | overall budget |
| `min_free_ram_gb` | 4 | RAM that must stay free on the PC |
| `mode` | `auto` | `auto` or `manual` |
| `away`, `away_minutes` | all cores but one, 75% of RAM, 10 | the budget while nobody uses the PC, and when that starts; 0 minutes turns it off |
| `manual` | as `cpu`, `ram_gb` and `min_free_ram_gb` | the budget in manual mode |
| `demanding` | a sixth of the cores, 20% of RAM | the budget beside a demanding app; 0 cores starts no new builds |
| `detect_demanding` | true | recognize demanding apps by themselves |
| `demanding_apps`, `not_demanding_apps` | none | more demanding apps, and ones to leave out |
| `reuse_minutes` | 120 | how long a pass counts, 0 to always run |
| `agents` | 1 | how many agents may run on Strata at once, 0 for none |
| `workflow` | see [the workflow](workflow.md#models-effort-and-items-at-once) | models, effort and items at once for the plugin |
| `max_jobs` | 0 | most jobs at once, 0 for no limit |
| `hard_ram_limit` | false | builds that go over the RAM budget fail |
| `low_priority` | true | keeps the PC responsive during builds |
| `run_limit_minutes` | 60 | cancels builds that hang (180 for a project's test command) |
| `orphan_minutes` | 15 | cancels jobs nobody is waiting for |
| `ram_wait_minutes` | 10 | then starts one job even if RAM is low |
| `keep_logs`, `max_log_mb` | 200, 500 | how much history to keep |
| `extra_settings` | none | more Claude Code settings files with permission rules |

## Limits

- Docker builds run inside Docker's own virtual machine. papercrane measures that
  machine and counts its growth towards the build, but can't cap it. If several
  Docker builds run at once, the use is split evenly between them. Limit the
  machine itself in Docker or `.wslconfig`.
- A project with its own queue inside its test command keeps its place in papercrane while
  it waits there. Such a queue can step aside when `PAPERCRANE_JOB` is set, which papercrane
  does for every job.
- Tests with tight time limits may fail while builds are slowed down, or when several
  builds get busy at the same time.
- Dev servers and watchers are never queued, and neither is a command line that
  contains one.
- Shell aliases and functions from your profile don't exist inside queued jobs.
- Rules passed only on the command line, such as `--disallowedTools`, aren't seen
  by the hook. Put them in a settings file.
- Commands typed in your own terminal aren't queued unless you use `papercrane run`.

## Problems

| What you see | What to do |
|---|---|
| Builds aren't queued | `papercrane check "the command"`, then restart the session |
| "used by another program" | change `port` in `config.json`, then `papercrane stop` |
| A job waits for a long time | the page shows the reason; raise the budget or bump it |
| Windows warns about the program | it isn't signed; build it yourself as shown below |

To update, run `setup.ps1 -Only queue` or `papercrane.exe install` from the new version. Both let
running builds finish first, and setup asks only what you haven't decided yet.

Remove it with `papercrane uninstall`, `papercrane stop`, then delete
`%LOCALAPPDATA%\papercrane`. Setup's entry in your PATH does no harm, but you can delete it too.

## Develop

Go 1.26 or newer, no other dependencies.

```
go test ./...
go build -trimpath -ldflags "-s -w" -o papercrane.exe ./cmd/papercrane
```

See [the design](design/queue.md) and [CONTRIBUTING.md](../CONTRIBUTING.md).
