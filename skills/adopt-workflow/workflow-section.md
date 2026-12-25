## Workflow settings

This project uses the dean-agent-workflow plugin for Plane work items, worktrees,
reviews and merges. Its rules are shown at the start of every session; its skills
(`pick-up-item`, `review-work`, `merge-branch`, `merge-train`, `finish-item`, `archive-session`,
`coordinate-items`, `plan-in-plane`, `delegate-to-strata`) give the steps. Where this file differs from the
plugin, follow this file.

- Owner: <name of the person who decides; agents ask them>
- Plane project: <IDENTIFIER>
- Test command: `<command run from the repository folder>`
- Integration branch: `<branch agents merge into>`   <leave this line out to use main; see adopt-workflow, "Integration branch">
- No-test-run files: `*.md`
- Shared files: `AGENTS.md`, `README.md`<, other files many items change>
- Merge train: off   <on or off; see adopt-workflow, "Merge train">
- Strata delegation: off   <off, smart or strata-first; see the delegate-to-strata skill>
- Strata commands: `<command>`, `<command>:*`   <what Strata may run besides the test command; see adopt-workflow, "Strata commands">
