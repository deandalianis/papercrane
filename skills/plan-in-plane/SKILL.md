---
name: plan-in-plane
description: Use when asked to plan work in Plane, write up a feature or bug as work items, split work into items, or create epics, cycles, modules or "Blocked by" links, in a project whose AGENTS.md has a "Workflow settings" section.
---

# Plan work in Plane

You may create work items without asking the owner first. Afterwards, tell the owner
which items you created (identifiers, names, difficulty, "Blocked by" lines, parent),
in chat and, when another item led to them, in a comment on that item. Ask before you
edit the description of an existing item you are not working on, before you delete or
cancel an item, and before you add items to a cycle.

## What a work item is

Each item is one piece of work that one session can pick up, finish, review and merge
on its own. The Plane project is the one the "Plane project" setting names.

Its description has these parts, in this order:

```
<One or two paragraphs: what to do and why. Who asked for it, and when.>

**Done when**
- <A check someone else can make, such as "A test covers X" or "The menu shows Y".>
- <...>

<Which details are your own defaults, not the owner's words, so the owner can change them.>

**Difficulty:** <easy | medium | hard> — <one-line reason>

**Blocked by:** KEY-12, KEY-15
```

- Rate every item's difficulty as
  [model-and-effort.md](../coordinate-items/model-and-effort.md) says. The rating
  decides which model and effort its session and its reviewer run on, so tell the
  owner the rating with the rest of the item.
- Before you create an item, search the project for one that already covers the work
  (`mcp__plane__workitem` list), so that no two items do the same thing.

- Leave out "Blocked by" when nothing blocks the item. Name a design note, such as
  `docs/design/<name>.md`, in the text or a "Done when" point when there is one.
- Send the description as HTML (`description_html`), with "Done when" as a bold
  paragraph followed by a list.
- Write "Done when" points as checks, not tasks. The session that finishes the item
  ticks every one before it moves the item to Done.
- New items go in Backlog, or Todo when they are ready to start now.

## Grouping

- **Heading (parent item):** when several items make up one larger piece, create a
  parent item for it and set each item's parent to it. The session that finishes the
  last child moves the heading to Done.
- **Epic:** an item whose type is "Epic"
  (`mcp__plane__workitem_type` resolve, name "Epic"), for work that spans many
  headings.
- **Cycle:** a time box, such as a slice or a sprint (`mcp__plane__cycle`). Add items to
  it only when the owner asks.
- **Module:** a lasting area of the project (`mcp__plane__module`), when the project
  uses them.

## Splitting work

- Prefer items that are unlikely to change the same files, so they can run side by
  side (see `coordinate-items`).
- Put an item that needs another's result behind a "Blocked by" line, and also add a
  "blocked by" relation in Plane (`mcp__plane__workitem_relation`) when the project
  uses them.
- An item that only changes `.md` files needs no test run, so documentation can be its
  own item.
