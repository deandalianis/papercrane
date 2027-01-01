"""Which model and effort each kind of work gets, and how many items may run at once.

The owner chooses these on the Settings page of the queue, which keeps them in its
config.json. A project's AGENTS.md wins over them. Without either, the defaults below hold.

    python work_choices.py [folder in the project]
"""

import json
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from workflow_settings import load_settings, read_text  # noqa: E402

LEVELS = ("easy", "medium", "hard")
MODELS = ("haiku", "sonnet", "opus", "fable")  # from the smallest to the strongest
EFFORTS = ("low", "medium", "high", "xhigh", "max")
DEFAULTS = {"easy": ("sonnet", "medium"), "medium": ("sonnet", "medium"), "hard": ("opus", "high")}
ITEMS_SETTING = "Items at once"
RATINGS_SETTING = "Ratings"
RATINGS = {
    "auto": "a coordinator may change one by itself, higher or lower",
    "lower": "a coordinator may lower one by itself, and asks the owner before it raises one",
    "ask": "a coordinator asks the owner before it changes one",
}


def queue_config():
    """What the Settings page saved, or {} where there is none or it can't be read."""
    home = os.environ.get("PAPERCRANE_HOME")
    if not home:
        base = os.environ.get("LOCALAPPDATA") or os.path.join(
            os.path.expanduser("~"), ".local", "share")
        home = os.path.join(base, "papercrane")
    try:
        found = json.loads(read_text(os.path.join(home, "config.json")) or "{}")
        found = found.get("workflow")
    except (ValueError, AttributeError, RuntimeError):
        return {}
    return found if isinstance(found, dict) else {}


def choices(settings, saved):
    """Return ({level: (model, effort)}, most items at once or 0, what was not understood)."""
    levels, unknown = {}, []
    for level in LEVELS:
        model, effort = DEFAULTS[level]
        chosen = saved.get(level)
        if isinstance(chosen, dict):
            model = chosen.get("model") if chosen.get("model") in MODELS else model
            effort = chosen.get("effort") if chosen.get("effort") in EFFORTS else effort
        name = level.capitalize() + " items"
        for word in re.findall(r"[a-z]+", (settings or {}).get(name, "").lower()):
            if word in MODELS:
                model = word
            elif word in EFFORTS:
                effort = word
            else:
                unknown.append("%s: %s" % (name, word))
        levels[level] = (model, effort)
    items = saved.get("items")
    items = items if isinstance(items, int) and not isinstance(items, bool) and items > 0 else 0
    value = (settings or {}).get(ITEMS_SETTING, "").strip()
    if value:
        number = re.match(r"\d+", value)
        if number:
            items = int(number.group())
        elif value.lower().startswith("no limit"):
            items = 0
        else:
            unknown.append("%s: %s" % (ITEMS_SETTING, value))
    return levels, items, unknown


def ratings(settings, saved):
    """Return ("auto", "lower" or "ask", what was not understood)."""
    chosen = saved.get("ratings")
    chosen = chosen if isinstance(chosen, str) and chosen in RATINGS else "auto"
    value = (settings or {}).get(RATINGS_SETTING, "").strip()
    if not value:
        return chosen, []
    word = re.match(r"[a-z]*", value.lower()).group()
    if word in RATINGS:
        return word, []
    return chosen, ["%s: %s" % (RATINGS_SETTING, value)]


def table(levels):
    """Return [(who, [(model, effort) for each level])] for everyone the workflow starts."""
    def lower(effort):
        return EFFORTS[max(0, EFFORTS.index(effort) - 1)]

    def at_most(value, limit, order):
        return order[min(order.index(value), order.index(limit))]

    rows = {"Item session": [], "Code reviewer": [], "Review after a rebase": [],
            "Merge train": [], "Read-only helper": []}
    for level in LEVELS:
        model, effort = levels[level]
        rows["Item session"].append((model, effort))
        rows["Code reviewer"].append((model, effort))
        rows["Review after a rebase"].append((model, effort if level == "medium" else lower(effort)))
        rows["Merge train"].append((model, at_most(effort, "medium", EFFORTS)))
        helper = "sonnet" if level == "hard" else "haiku"
        rows["Read-only helper"].append((at_most(helper, model, MODELS), "low"))
    return list(rows.items())


def report(settings, saved):
    levels, items, unknown = choices(settings, saved)
    lines = ["| Who | easy | medium | hard |", "| --- | --- | --- | --- |"]
    for who, cells in table(levels):
        lines.append("| %s | %s |" % (who, " | ".join("%s, %s" % cell for cell in cells)))
    lines.append("")
    lines.append("Most items at once in this project: %s" % (items or "no limit"))
    rule, more = ratings(settings, saved)
    lines.append("Ratings: %s" % RATINGS[rule])
    for value in unknown + more:
        lines.append("Not understood in AGENTS.md, so ignored: %s" % value)
    return "\n".join(lines) + "\n"


def main():
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    try:
        settings, _root = load_settings(sys.argv[1] if len(sys.argv) > 1 else None)
    except RuntimeError as error:
        print(error, file=sys.stderr)
        return 1
    sys.stdout.write(report(settings, queue_config()))
    return 0


if __name__ == "__main__":
    sys.exit(main())
