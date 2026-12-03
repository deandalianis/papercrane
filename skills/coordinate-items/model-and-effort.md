# Choosing a model and effort

Every agent or session the workflow starts gets a model and a reasoning effort that fit
how hard its task is. A cheap model on a hard item wastes more than it saves, because
the work comes back wrong; a strong model at high effort on a one-line fix wastes
tokens. Where the project's AGENTS.md sets its own choices, follow AGENTS.md.

## Rate the difficulty

Each work item carries a line `**Difficulty:** easy | medium | hard — <reason>` in its
description (`plan-in-plane` writes it). If an item has none, rate it yourself from its
description, its "Done when" list and the files it will likely touch, and say which
rating you chose and why when you start it.

| Difficulty | Typical items |
| --- | --- |
| easy | Changes only `.md` files; a fix in one place whose cause is already known; a rename, a setting, a text or data change; a clear spec that needs no design choice. |
| medium | A feature or fix across a few files with a clear design; new tests for it; a bug whose cause still has to be found but lies in one area. |
| hard | Design choices left open; changes across many parts of the code; concurrency, persistence, migrations, security or performance; a bug whose cause is unknown and may be anywhere; any item an earlier attempt failed at. |

When in doubt between two ratings, take the higher one.

## Pick the model and effort

| Who | easy | medium | hard |
| --- | --- | --- | --- |
| Item session (`coordinate-items`) | Sonnet, `medium` | Sonnet, `high` | Opus, `high` |
| Code reviewer (`review-work`) | Sonnet, `medium` | Sonnet, `high` | Opus, `high` |
| Review after a rebase | Sonnet, `medium` | Sonnet, `medium` | Opus, `medium` |
| Read-only helper (searching, listing, summarising files) | Haiku, `low` | Haiku, `low` | Sonnet, `medium` |

- Use `xhigh` or `max` effort only when the owner asks for it.
- **Item sessions** (`mcp__ccd_session__start_session`, "fresh" context): pass `model`
  as a full model id of the same generation as your own (if you run
  `claude-opus-5-5`, Sonnet is `claude-sonnet-5-5`), and pass `effort`. For a hard item,
  leave `model` out so the session inherits yours. A session cannot get a stronger model
  or a higher effort than the coordinator's: if a hard item needs more than you run on,
  tell the owner before you start it.
- **Agents** (the Agent tool): pass `model` as `haiku`, `sonnet` or `opus`, and `effort`.

## Change course

- If an item turns out harder than its rating (its session reports repeated test
  failures it cannot explain, a design question it cannot settle, or a failed review),
  the session says so in a comment and corrects the **Difficulty** line. The
  coordinator then raises the session's model or effort
  (`mcp__ccd_session_mgmt__set_session_model`, `mcp__ccd_session_mgmt__set_session_effort`)
  up to its own, and asks the owner for anything above that.
- Never lower a session's model or effort while it works on an item.
- A reviewer that finds serious problems on an item rated easy or medium: raise the
  rating one step and run the next review at the new rating.
