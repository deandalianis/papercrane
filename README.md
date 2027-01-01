# deanery

**Run many Claude Code agents on one PC without them getting in each other's way.**

One agent is easy. With ten, they edit the same files, push over each other, and start ten
test runs at once until the PC stops responding. deanery has two parts that solve this. Use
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
  editor, builds keep to a few cores.
  When you leave the PC, builds may use nearly all of it.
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

## Install

You need Windows 10 or 11, [Claude Code](https://claude.com/claude-code), Git, Python 3 and
[Go](https://go.dev/dl/) 1.26 or newer. The workflow also needs a Plane workspace and its MCP
server. In PowerShell:

```powershell
git clone https://github.com/deandalianis/deanery
cd deanery
powershell -ExecutionPolicy Bypass -File setup.ps1
```

The script first checks what is missing and how to get it. `-Only queue` or `-Only plugin`
installs one part, and `-Check` changes nothing. Then restart your Claude Code sessions.

To use the workflow in a project, tell Claude there: *set up this project for the agent
workflow*.

<details>
<summary>Only the plugin, without the script</summary>

In a Claude Code session:

```
/plugin marketplace add deandalianis/deanery
/plugin install deanery@deanery
```

To get new versions by themselves, add this to `~/.claude/settings.json`:

```json
"extraKnownMarketplaces": {
  "deanery": {
    "source": { "source": "github", "repo": "deandalianis/deanery" },
    "autoUpdate": true
  }
},
"enabledPlugins": { "deanery@deanery": true }
```

</details>

To remove the queue again: `deanery uninstall`.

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

[GPL-3.0](LICENSE). You may use, change and share deanery. If you distribute a changed version, its
source must be available under the same license.
