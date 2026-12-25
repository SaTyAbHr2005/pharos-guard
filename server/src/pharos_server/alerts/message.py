"""What an alert says. It never holds a preview, a path or content.

An alert is the JSON object of the web request. The email says the same in words.
"""

from collections.abc import Mapping
from datetime import datetime
from typing import Any

from ..api.callers import write_time
from ..chat.message import agent_name, clean
from ..workers.sequences import read_rules
from .config import SEVERITIES

_NEWS = {
    "opened": "Pharos opened an incident.",
    "worse": "An incident became more severe.",
    "reopened": "Something new was added to a closed incident, so it is open again.",
    "more": "There are too many alerts to send one for each incident.",
}
_NO_TITLE = "Something happened that somebody should look at"

Titles = Mapping[str, tuple[str, str]]


def read_titles() -> dict[str, tuple[str, str]]:
    """Return the title and the severity of each rule, from the files of the rules."""
    return {one.id: (one.title, one.severity) for one in read_rules()}


def make_alert(
    kind: str, incident_id: str, found: Mapping[str, Any], titles: Titles, pages: str, details: bool
) -> dict[str, Any]:
    """Write the alert about one incident."""
    rules, rank = [], []
    for one in found["rules"]:
        rule, _, version = one.partition("@")
        title, severity = titles.get(rule, (_NO_TITLE, "low"))
        number = int(version) if version.isascii() and version.isdigit() else None
        rules.append({"id": rule, "version": number, "title": title})
        rank.append(SEVERITIES.index(severity))
    alert = {
        "type": kind,
        "incident_id": incident_id,
        "severity": found["severity"],
        "title": rules[rank.index(min(rank))]["title"] if rules else _NO_TITLE,
        "rules": rules,
        "sessions": found["sessions"],
        "events": found["events"],
        "first_at": write_time(found["first_at"]),
        "last_at": write_time(found["last_at"]),
        "url": f"{pages}/incidents/{incident_id}",
    }
    if details:
        alert["person"] = clean(found["name"], 100) or None
        alert["agents"] = sorted({agent_name(one) for one in found["agents"]})
    return alert


def make_more(counts: Mapping[str, int], pages: str) -> dict[str, Any]:
    """Write the one alert that stands for many. counts has the incidents of each severity."""
    number = sum(counts.values())
    return {
        "type": "more",
        "incident_id": None,
        "severity": next((one for one in SEVERITIES if counts.get(one)), "low"),
        "title": f"{number} more incident" + ("" if number == 1 else "s"),
        "rules": [],
        "sessions": None,
        "events": None,
        "first_at": None,
        "last_at": None,
        "url": f"{pages}/incidents",
        "more": {one: counts[one] for one in SEVERITIES if counts.get(one)},
    }


def subject(alert: Mapping[str, Any]) -> str:
    """Return the subject of the email: the severity and the title, and nothing of a person."""
    return f"{alert['severity'].capitalize()}: {alert['title']}"


def text(alert: Mapping[str, Any]) -> str:
    """Return the email as plain text."""
    lines = [_NEWS[alert["type"]], "", f"Severity: {alert['severity']}"]
    if alert["type"] == "more":
        lines += [f"{alert['title']}:"]
        lines += [f"- {severity}: {number}" for severity, number in alert["more"].items()]
        lines += ["", "The next alerts wait for 10 minutes."]
    else:
        lines += [f"Found: {one}" for one in dict.fromkeys(r["title"] for r in alert["rules"])]
        lines += [f"Sessions: {alert['sessions']}", f"Events: {alert['events']}"]
        lines += [f"First event: {_moment(alert['first_at'])}"]
        lines += [f"Last event: {_moment(alert['last_at'])}"]
    if alert.get("person"):
        lines.append(f"Person: {alert['person']}")
    if alert.get("agents"):
        lines.append(f"Agents: {', '.join(alert['agents'])}")
    return "\n".join([*lines, "", f"Open it in Pharos: {alert['url']}", ""])


def _moment(time: str) -> str:
    return datetime.fromisoformat(time).strftime("%Y-%m-%d %H:%M UTC")
