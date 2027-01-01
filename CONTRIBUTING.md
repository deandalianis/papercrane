# Contributing

Bug reports and ideas are welcome as issues. For a larger change, open an issue first, so that
we can agree on it before you spend time.

## What is where

| Folder | What |
| --- | --- |
| `cmd/papercrane`, `internal` | The queue, in Go, with no dependencies. The status page is one file: `internal/server/page.html`. |
| `skills`, `hooks`, `.claude-plugin` | The Claude Code plugin. The hooks are Python 3 with no dependencies. |
| `tests` | Tests of the plugin. Those of the queue are next to its code. |
| `docs` | Reference, and the reasons behind the design. |

## Test

```
go vet ./...
go test ./...
python -m unittest discover -s tests
```

`go test ./...` takes several minutes, because the end-to-end tests start real builds. They use
a service and settings of their own, so a queue that you have installed isn't touched.

To try a change next to an installed queue, set `PAPERCRANE_HOME` to an empty folder and choose
another `port` in the `config.json` there.

## Release

Raise both versions named below to the same number and push a tag such as `v1.2.0`. GitHub then
builds `papercrane.exe` and puts it with its checksum on the Releases page, where `setup.ps1`
finds it. Without that release, people without Go can't install this version.

## Rules

- Commit messages are one line that says what changes, such as "Keep waiting jobs through an
  update".
- A bug fix comes with a test that failed before it.
- After changing a skill or hook, raise `version` in `.claude-plugin/plugin.json`. After
  changing the queue, raise `Version` in `internal/server/http.go`. Installed copies look at these
  to update.
- Text that users read is short and plain.

By contributing you agree that your work is under the [GPL-3.0](LICENSE).
