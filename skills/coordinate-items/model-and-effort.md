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
| Item session (`coordinate-items`) | Sonnet, `medium` | Sonnet, `medium` | Opus, `high` |
| Code reviewer (`review-work`) | Sonnet, `medium` | Sonnet, `medium` | Opus, `high` |
| Review after a rebase | Sonnet, `low` | Sonnet, `medium` | Opus, `medium` |
| Merge train (`merge-train`), by the hardest item in it | Sonnet, `medium` | Sonnet, `medium` | Opus, `medium` |
| Read-only helper (searching, listing, summarising files) | Haiku, `low` | Haiku, `low` | Sonnet, `low` |

- `high` is for hard items only: below that it costs more without better results, and
  "Change course" raises a session that struggles. Never go below `medium` for an
  item session, which has a lot of process to follow.
- Use `xhigh` or `max` effort only when the owner asks for it.
- **Item sessions** (`mcp__ccd_session__start_session`, "fresh" context): pass
  `effort`, and pass `model` only as an id the app offers (read your own session's
  `model` with `mcp__ccd_session_mgmt__get_session`, and take the Sonnet or Haiku id
  of the same generation; if a start refuses the id, start without `model` and lower
  it afterwards with `mcp__ccd_session_mgmt__set_session_model`). For a hard item,
  leave `model` out so the session inherits yours.
- A session cannot get a stronger model or a higher effort than the coordinator's.
  Before starting items, check your own model and effort. If you run on less than
  the hardest item you will start needs (for example Sonnet with a hard item), tell
  the owner and start that item only when the owner says so.
- **Agents** (the Agent tool): pass `model` as `haiku`, `sonnet` or `opus`, and `effort`.

## Change course

- If an item turns out harder than its rating (its session reports repeated test
  failures it cannot explain, a design question it cannot settle, or a failed review),
  the session corrects the **Difficulty** line (that line only), comments on why and
  ends its turn with a "Rating raised" status. The coordinator then raises the session's model or effort
  (`mcp__ccd_session_mgmt__set_session_model`, `mcp__ccd_session_mgmt__set_session_effort`)
  up to its own, and asks the owner for anything above that.
- Never lower a session's model or effort while it works on an item.
- A reviewer that finds serious problems on an item rated easy or medium: raise the
  rating one step and run the next review at the new rating.
