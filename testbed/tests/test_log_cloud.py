"""The pretend log files follow docs/connectors.md, section 10. Nothing here was captured."""

import hashlib
import json
from datetime import UTC, datetime, timedelta
from urllib.parse import urlencode, urlsplit

from pharos_testbed import log_cloud as sim
from pharos_testbed.vendor_cloud import Somebody

PRIYA = Somebody("user-1", "priya@example.com")
NOW = datetime(2027, 1, 2, 10, tzinfo=UTC)
HERE = f"/v1/compliance/workspaces/{sim.WORKSPACE}/logs"
KEY = {"authorization": "Bearer key"}


def listed(cloud, after, **more):
    query = {"event_type": "CONVERSATION_MESSAGE", "after": after.isoformat()} | more
    status, _, body = cloud.answer(f"{HERE}?{urlencode(query)}", KEY)
    return status, json.loads(body)


def test_the_list_and_a_file():
    cloud = sim.LogCloud("key")
    cloud.now = lambda: NOW
    for minutes in (30, 20, 10):
        end = NOW - timedelta(minutes=minutes)
        cloud.add(sim.says(PRIYA, "chat", str(minutes), end), end=end)
    cloud.add(sim.says(PRIYA, "chat", "too old", NOW), end=NOW - timedelta(days=31))
    cloud.add(sim.app(PRIYA, "chat", "drive", NOW, input={}), end=NOW)
    status, page = listed(cloud, NOW - timedelta(days=40), limit=2)
    assert status == 200 and len(page["data"]) == 2 and page["has_more"] is True
    _, rest = listed(cloud, datetime.fromisoformat(page["last_end_time"]))
    assert len(rest["data"]) == 1 and rest["has_more"] is False
    about = page["data"][0]
    status, headers, _ = cloud.answer(f"{HERE}/{about['id']}", KEY)
    place = urlsplit(headers["Location"])
    assert status == 307 and place.hostname != "api.chatgpt.com"
    status, _, data = cloud.answer(place.path, {})
    assert status == 200 and hashlib.sha256(data).hexdigest() == about["file_sha256"]
    assert json.loads(data)["message"]["content"]["value"] == "30"
    assert cloud.answer(place.path, {})[0] == 403  # an address counts once


def test_what_it_refuses():
    cloud = sim.LogCloud("key")
    name = cloud.add(sim.codex(PRIYA, "PROMPT_SENT", NOW, prompt_text="x"))
    assert cloud.answer(HERE, {})[0] == 401
    assert cloud.answer(HERE, KEY)[0] == 400
    assert cloud.answer(f"{HERE}/other", KEY)[0] == 404
    place = urlsplit(cloud.answer(f"{HERE}/{name}", KEY)[1]["Location"]).path
    assert cloud.answer(place, KEY)[0] == 403  # the key has no business there
