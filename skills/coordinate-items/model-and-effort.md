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
| hard | Design choices left open; changes across many parts of the code; concurrency, persistence, migrations, security or performance; a bug whose cause is unknown and may be anywhere; any item that failed two rounds ("Change course"). |

When in doubt between two ratings, take the lower one: "Change course" raises an item that
turns out harder, and a strong model on every doubtful item costs far more.

An item isn't hard because it touches money, sign-in, rights or private data. Those need a
stronger *reviewer* (see below), not a stronger writer. It is hard when something in the
"hard" row is true of it.

A coordinator checks the rating before it starts an item, because the code may have changed since.
If another row above fits better, change the rating, higher or lower: correct the
**Difficulty** line (that line only) with the fact from that row that is true of the item, and tell
the owner in one line. "It is about money" or "it may be tricky" is no such fact.
The owner may have limited this: the "Ratings" line that `work_choices.py` prints says what
you may change by yourself. For the rest, ask the owner first.

## Pick the model and effort

The owner chooses these on the Settings page of the queue, or for one project in its
AGENTS.md. Run this from the project's folder just before you start a session or an agent
(the session rules show the full path), and take the row of whom you start and the column
of the item's difficulty:

```
python "<plugin>/hooks/work_choices.py"
```

"Merge train" goes by the hardest item in it. A "Read-only helper" searches, lists or
summarises files. The lines below the table say how many items may run at once, and whether a
coordinator may change a rating.

- Without other choices, easy and medium items get Sonnet at `medium` and hard ones Opus at
  `high`. More effort on an easier item costs more without better results, and "Change
  course" raises a session that struggles.
- Go above the table only when the owner asks for it, or for a reviewer: changes to money,
  sign-in, rights or private data get the reviewer of the "hard" column, whatever the rating.
- **Item sessions** (`mcp__ccd_session__start_session`, "fresh" context): pass
  `effort`, and pass `model` only as an id the app offers (read your own session's
  `model` with `mcp__ccd_session_mgmt__get_session`, and take the Sonnet or Haiku id
  of the same generation; if a start refuses the id, start without `model` and lower
  it afterwards with `mcp__ccd_session_mgmt__set_session_model`). If the
  table names the model you run on yourself, leave `model` out so the session inherits yours.
- A session cannot get a stronger model or a higher effort than the coordinator's.
  Before starting items, check your own model and effort. If you run on less than
  the hardest item you will start needs (for example Sonnet with a hard item), tell
  the owner and start that item only when the owner says so.
- **Agents** (the Agent tool): pass `model` as `haiku`, `sonnet` or `opus`, and `effort`.

## Change course

A failed round is a review that finds serious problems, or tests that still fail after the
session's own fixes and that it can't explain. An item rated easy or medium goes up in two
steps, never at once to the model of a hard one:

1. **After the first failed round** the rating and the model stay. Only the effort goes up, to
   that of the "hard" column (`high`, unless the owner chose another). The same session fixes the findings, and the fixes are reviewed again with the same
   reviewer as before.
2. **After the second failed round** the item is hard. The session corrects the
   **Difficulty** line (that line only), comments on what failed twice, and gets the model and
   effort of the "hard" column.

- The session reports each step with a "Rating raised" status that names the round: "Rating raised
  on SHOP-90: first failed round, needs more effort." The coordinator then sets
  the effort or the model
  (`mcp__ccd_session_mgmt__set_session_effort`, `mcp__ccd_session_mgmt__set_session_model`),
  and asks the owner for anything above the "hard" column or above its own.
- A session without a coordinator can't change its own model. It asks the owner for the step.
- A design question that the item leaves open goes to the owner. It is no reason for a
  stronger model.
- Never lower a session's model or effort while it works on an item. Another item given to the same
  session starts again from its own rating.
