# Security

Please don't report a security problem in a public issue. Use
[Report a vulnerability](https://github.com/deandalianis/papercrane/security/advisories/new)
instead. Only the maintainer sees it.

Say which version you use (`papercrane version`), what someone could do, and how to repeat it.
Only the latest release gets fixes.

## What papercrane may do on your PC

- It runs the commands that Claude Code already wanted to run, with your own rights.
- Its service and status page listen only on `127.0.0.1` and need a token that is kept in your
  user folder.
- It collects nothing and reports nothing. It goes online only to install or update itself from this
  repository, and when you let a local agent read a website (`--fetch`).
