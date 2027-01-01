# Design of the queue

## Why

Several projects on one Windows PC are built and tested by Claude Code agents
at the same time. Their builds fight over CPU and RAM. papercrane gives the whole PC
one queue and one overall budget.

## Goals

- Agents keep typing normal commands. Heavy ones are queued without them asking.
- One overall CPU and RAM budget, changeable while builds run.
- A page and a command that show what runs, what waits and why.
- A problem in papercrane never stops work: builds then run without the queue.

Not goals: several PCs, replacing the workflows that choose what to build, and
acting as a security boundary.

## Approaches

| | Trade-off |
|---|---|
| **Local service and a Claude Code hook (chosen)** | Agents can't forget it. More to build. |
| Queue as an MCP tool | Less to build, but agents can go around it. |
| Shared lock file | Smallest, but no priorities, RAM awareness or page. |

## How it works

```
Claude Code --command--> papercrane hook --rewritten--> papercrane run --> service
                             |                          ^             |
                       light commands              live output    job object
                       run untouched               and exit code  (all builds)
                                                                      |
                                                                  job object
                                                                  (one build)
```

1. The hook reads each Bash or PowerShell command. If the project is managed and
   the command is heavy, it saves the command as a ticket and swaps in
   `papercrane run --ticket ID # original`. A leading `cd` or `export` stays outside,
   so it still affects the agent's shell.
2. `papercrane run` sends the command, folder and environment to the service, then
   prints the output and returns the build's exit code.
3. The service starts jobs that fit. Each runs in its own Windows job object,
   inside one that holds all builds and carries the CPU limit.
4. After 9.5 minutes `papercrane run` returns exit code 75 and a `wait` command,
   because Claude Code stops commands at 10 minutes. The build carries on.

## Scheduling

Order: bumped jobs, then jobs that waited over 10 minutes, longest first. The rest
take turns: the project with the fewest reserved cores, then the project that
started a job longest ago, then arrival. A job starts when all of these hold:

- its CPU and RAM fit in what is left of the budget
- enough RAM stays free on the PC, counting RAM that running jobs may still take
- the same tool isn't already running in the same folder

Smaller jobs may overtake one that doesn't fit, for at most 10 minutes. After that,
only bumped jobs pass the one that has waited longest. A job that can't run anyway
blocks nobody: one that is on hold, whose folder is busy, or that needs Docker while
Docker is held back. A job larger than the budget starts only when nothing else
runs. If the PC stays low on RAM for 10 minutes and nothing is running, one job
starts anyway.

### Cores that are reserved but not used

Jobs reserve far more CPU than they use, because many steps wait for a disk, a
server or a timer. So a job keeps its whole reservation for its first minute. After
that it counts for its highest use in the last minute, evened out over 5 seconds,
plus half a core.

- **A job that gets busy again** counts for more within seconds, up to what it
  reserved. Jobs that started in the meantime keep running, so the reservations can
  add up to more than the budget. The CPU cap holds for all builds together, so they
  share the budget and get slower. Nothing new starts until the numbers fit again.
  Going down takes a minute, so a short pause between two steps frees nothing.
- **Never more than reserved.** A job that takes more than it asked for would
  otherwise stop the whole queue, which doesn't make it faster.
- **Low use can also mean that a job gets too little.** While builds step aside for a
  demanding app, use 90% of their budget, or the whole PC is 95% busy for some seconds, every job
  counts for its whole reservation, and for a minute after that. Without this, a full
  budget would look empty and let in more and more jobs. For the same reason a run
  that was held down for over a tenth of its time never lowers what its command
  reserves next time.
- **Docker jobs** always keep their whole reservation. The cap can't slow them down.
- **RAM** isn't treated this way. It can't be shared by going slower, and a job may
  need the most at its very end.

The price is that tests with tight time limits may slow down when several jobs get
busy together.

### RAM that is reserved but not used

Running jobs rarely all need the most RAM at the same moment. So of what they
reserved but don't use yet, papercrane counts four fifths, and always at least what the
one with the most left may still take. For the RAM that must stay free there is a second
limit: three quarters of it stay free even if all of them need the most at once, unless
a job takes more than it reserved. With `hard_ram_limit`, a build over the budget fails,
so there every reservation counts in full.

The four fifths come from replaying 181 recorded jobs on a PC with 64 GB, of which other
programs used 37. History only has each job's peak, so this was tried with jobs that reach
it early, late and in between. The average wait fell from about 11 to about 7 minutes,
together with letting small jobs pass for 10 minutes instead of 5. With 8 GB to stay
free, the lowest was 7 GB, and 4.7 GB before. Without the second limit it was 2.5.
Counting less saves more time, but the real peaks of jobs that ran together add up to
most of what they reserved. Reserving by what a tool usually took in a project, as for
cores, was tried too. It saved little and was too low more often.

### Place and estimate

The place of a job is its place in the order above, leaving out jobs on hold. The
estimate plays the same rules forward with past run times: the middle one of the
very same command's last 20 runs, or of the same tool's in the project if there are at
least three. A running job is compared only with runs that took longer than it has so
far. A job without past runs counts as one that never ends, so there is no estimate
for a job that has to wait for it. There is none either while the queue is paused or
builds step aside. New jobs count for their whole reservation in this, so the
estimate tends to be late, and it knows nothing of jobs that are yet to come.

A command that ran before uses the largest of its last five successful
measurements. A new command uses its rule's guess for RAM. For CPU it goes by the
project's last 20 successful runs of the same tool: enough for three in four of
them, but at least half the guess, because builds that share a full PC each get
less and would teach it ever smaller numbers. With fewer than three such runs, or
for commands queued by hand, it uses the guess.

## Decisions worth knowing

- **RAM budget is soft by default.** It decides what may start. A strict limit
  makes builds crash when they reach it, so `hard_ram_limit` is off.
- **Leftovers are ended with the job.** Build daemons would otherwise hold RAM
  that nobody counts. Gradle runs without its daemon for the same reason.
- **Sharing.** Identical commands in the same folder share a run only if it
  hasn't started. Sharing across worktrees is off per rule (`share`), because
  ignored files such as `.env` can differ.
- **Permissions.** Claude Code checks its rules against the swapped command, so
  the hook checks the original first. A deny match is left for Claude Code to
  block. An ask match still asks. Only a command whose every part is allowed is
  approved.
- **Access.** The service listens on 127.0.0.1 only. Submitting commands needs a
  secret file in the papercrane folder. The status page can't submit commands.

## Budgets, demanding apps and reused passes

- **Budgets.** One function picks the budget from the settings, the running apps
  and whether somebody uses the PC. The service applies it every second, to running builds too.
- **Stepping aside.** Builds are moved off the first cores and given idle
  priority. The app's own priority isn't raised, because that means opening its
  process, which protected programs may react to.
- **Slowed runs** don't count towards measurements or the run time limit.
- **Reused passes.** The helper process fingerprints the code before and after a
  check. Only if both match, and the first command of the last pipeline returned
  0, is the pass stored. Anything uncertain means a normal run.
- **Docker.** The growth of its machine since the job started is added to the
  job. Memory estimates only go up, because the machine rarely gives memory back.
- **Restarts.** Jobs that haven't started put themselves back in the queue.

## Failures, flaky checks and names

- **Failure reports.** `internal/report` has one list of patterns, one entry per kind
  of failure in a tool's output. The first match on a line names the failure and an end
  pattern closes its detail. General patterns come last and count as guesses, which
  are never mixed with sure finds. If a report would not save at least a quarter of the log,
  the log is shown whole.
- **Holding output back.** `papercrane run` prints a foreground job when it ends, because
  what was printed can't be taken back. Claude Code only shows the output to the agent at
  that point anyway. Background jobs still stream.
- **Pipes.** `build | tail` throws away what explains a failure and returns 0. The
  script gets a `tee` right after the first pipe, which writes `N.full.log`. An exit trap
  in front of the command saves bash's `PIPESTATUS`, which tells how the build itself
  ended. Nothing is added after the command, where an unfinished heredoc would swallow it.
  The caller still gets the exit code of its own command. Commands that read
  `PIPESTATUS` by place or use `set -x` get no `tee`. Only the last pipeline is known
  this way. For the others, papercrane mentions it when the copied output names a failed test,
  but doesn't call the job failed.
- **Flaky checks.** The helper process now looks at the code around every check, also
  ones that are never reused. A failure is stored under the check, the code and the
  environment. A pass that finds one is flaky, unless ignored files such as `dist` or
  `.venv` differ between the end of the failed run and the start of the passing one.
  Another check in between
  doesn't count if it wrote only what the failed one writes too, such as reports. With
  more than 60,000 ignored files nothing is claimed. The failure stays stored
  for a day, so that such a pass isn't reused, and it withdraws earlier passes of the
  same check on the same code. Exit codes that mean "stopped" or "couldn't start", and
  errors before `| head`, prove nothing and are left out.
- **Job names.** The rules that decide what is heavy also know which part it was, so they name
  the job. The item comes from the branch, if its key is the one in `AGENTS.md`, or
  from the folder.
- **Selftest.** It reads how long each core was idle. Little CPU for a build is only a problem if the
  cores it may use were free.

## Quiet runs

- **Draining.** Once a quiet run may start, nothing else does until it has run. Cores stand
  idle while the last builds end. The alternative, waiting for a moment when nothing runs,
  may never come.
- **Who counts as noise.** The CPU time of the whole PC minus that of the job. Disk and
  memory traffic of other programs isn't measured.
- **Graphics cards** are looked at only before a run, because their load can't be split
  between programs cheaply. It is reported, but it holds nothing back.
- **No guessing.** Words such as "perf" in a command don't make it a quiet run. They mostly
  match file names.

## Agents on Strata

- **A job like any other.** An agent can work for an hour. As a job it is visible, can be
  cancelled, and ends with everything it started. It reserves half a core, because the model
  server does the work. Agents have a limit of their own, as one model can rarely serve two.
- **Its tests are separate jobs.** The CLI gets the same hook as every chat. If the tests ran
  inside the agent's own job, nobody would count their cores and RAM.
- **Nothing may hold those tests back for good.** The agent ends only when they have run. So a
  pause and a paused project don't apply to them, a quiet run waits until the agent has ended, and an agent doesn't
  count as "something runs" for a job that needs the whole budget. Otherwise an update, which pauses
  the queue and waits for running jobs, would wait forever. A demanding app can hold them back, because it
  ends by itself.
- **The hook checks the agent's list.** A command that the hook allows skips the CLI's own
  rules, so the hook compares it with the list first. It refuses any other build or test, also a
  listed one with a pipe or `cd`: the CLI lets those through, and they would run uncounted in the
  agent's own job.
- **Settings of its own.** The CLI uses a settings folder inside papercrane's. The agent is refused if
  that folder sets permissions, hooks or plugins, because they would widen what it may do.

## Pausing builds that run

"Drain and pause" only keeps new jobs from starting. "Pause" also freezes the running ones:

- **Windows freezes the whole job object**, so every process of a build stops at once, also one
  that it starts in that moment. On other systems the process group gets a stop signal.
- **No pause ends a build.** If freezing fails, the build finishes and the queue says why.
- **Three kinds are never frozen.** Docker does the work outside the job object, an agent on
  Strata would lose its connection, and a measurement would be wrong.
- **A frozen job gives back its cores but not its RAM**, and its folder stays taken. So while one
  project is paused, the others use its cores.
- **The time it stood still is subtracted** from its time limit and from the statistics.
- **The freeze ends with the service.** An update therefore drains, and then restores the pause.
