"""The pretend cloud follows docs/connectors.md, section 7. Nothing here was captured."""

import base64
import hashlib
import hmac
import json
import threading
from datetime import UTC, datetime, timedelta
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import urlencode

import pytest

from pharos_testbed import vendor_cloud as sim

PERSON = sim.Somebody("user_1", "priya@example.com", ("finance",))
NOW = datetime(2026, 12, 28, 10, tzinfo=UTC)
KEY = "sk-" + "x" * 20
HEADERS = {"x-api-key": KEY, "anthropic-version": sim.VERSION}


def signed(secret, request):
    key = base64.b64decode(secret.removeprefix("whsec_"))
    text = b".".join((request.id.encode(), str(request.at).encode(), request.body))
    made = "v1," + base64.b64encode(hmac.new(key, text, hashlib.sha256).digest()).decode()
    return made in request.headers["webhook-signature"].split(" ")


def test_a_conversation_grows_and_every_request_has_all_of_it():
    secret = sim.new_secret()
    cloud, talk = sim.Cloud(secret), sim.Conversation(PERSON)
    first = cloud.prompt(talk.says("Hello", ("notes.txt", "a text")))
    use = sim.call("search", {"query": "x"}, type="third_party", toolset_name="crm")
    calls = cloud.tool_call(talk.calls(use))
    second = cloud.prompt(talk.result(use, "found"))
    bodies = [json.loads(one.body) for one in (first, calls, second)]
    assert [one["type"] for one in bodies] == ["prompt", "tool_call", "prompt"]
    assert [len(one["messages"]) for one in bodies] == [1, 1, 3]
    assert bodies[0]["messages"] == bodies[2]["messages"][:1]
    assert [one["type"] for one in bodies[0]["messages"][0]["content"]] == ["text", "attachment"]
    assert bodies[1]["messages"][0]["content"][0]["tool_info"]["toolset_name"] == "crm"
    assert "tool_info" not in bodies[2]["messages"][1]["content"][0]  # only in a tool_call
    assert bodies[2]["messages"][2]["role"] == "user"
    assert bodies[0]["actor"]["groups"] == [{"name": "finance"}]
    assert len({one["request_id"] for one in bodies}) == 3
    for request, body in zip((first, calls, second), bodies, strict=True):
        assert signed(secret, request) and request.id == body["request_id"]
        assert not signed(sim.new_secret(), request)
    edited = json.loads(cloud.prompt(talk.edit(0, "Something else")).body)
    assert len(edited["messages"]) == 1
    assert not signed(secret, first.forged()) and first.forged().body != first.body
    assert first.at - cloud.prompt(talk, late=600).at in (-600, *range(595, 606))
    cloud.secrets.append(sim.new_secret())
    both = cloud.prompt(talk)
    assert all(signed(one, both) for one in cloud.secrets)


def test_files_and_the_test_of_the_connection():
    cloud = sim.Cloud(sim.new_secret(), organization=None)
    talk = sim.Conversation(PERSON)
    body = json.loads(cloud.file(talk, "a.txt", b"abc").body)
    assert "messages" not in body and body["tenant_id"] is None
    assert base64.b64decode(body["file"]["content"]["data"]) == b"abc"
    assert json.loads(cloud.file(talk, "a.pdf").body)["file"]["content"]["type"] == "not_sent"
    test = json.loads(cloud.config_test().body)
    assert test["source"]["application"] == "config-test" and test["type"] == "prompt"


@pytest.mark.parametrize(
    ("status", "body", "action"),
    [
        (200, b'{"action": "allow"}', "allow"),
        (200, b'{"action": "deny", "deny_reason": "no", "reference_id": "ver_1"}', "deny"),
        (200, b'{"action": "ask"}', None),
        (200, b"[]", None),
        (200, b"", None),
        (403, b'{"action": "deny"}', None),
        (200, json.dumps({"action": "deny", "deny_reason": "x" * 501}).encode(), None),
        (200, json.dumps({"action": "deny", "reference_id": "a b"}).encode(), None),
    ],
)
def test_only_a_right_answer_counts(status, body, action):
    assert sim.read_answer(status, body).action == action
    assert sim.read_answer(status, b" " * (65 << 10) + body).action is None


def test_it_sends_only_to_this_machine():
    with pytest.raises(ValueError, match="this machine"):
        sim.Cloud(sim.new_secret(), "https://pharos.example.com/claude-enterprise/x")
    got = []

    class Handler(BaseHTTPRequestHandler):
        def do_POST(self):  # noqa: N802
            got.append((self.headers, self.rfile.read(int(self.headers["Content-Length"]))))
            self.send_response(200 if len(got) == 1 else 401)
            self.end_headers()
            self.wfile.write(b'{"action": "allow"}')

        def log_message(self, *_):
            pass

    server = HTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        address = f"http://127.0.0.1:{server.server_port}/x"
        cloud = sim.Cloud(sim.new_secret(), address, more_headers={"x-own": "1"})
        request = cloud.prompt(sim.Conversation(PERSON).says("Hello"))
        assert cloud.send(request) == sim.Answer(200, "allow")
        assert cloud.send(request) == sim.Answer(401, None)
    finally:
        server.shutdown()
        server.server_close()
    assert got[0][0]["webhook-id"] == request.id and got[0][0]["x-own"] == "1"
    assert got[0][1] == got[1][1] == request.body


# The records


def get(records, path, headers=HEADERS, **query):
    target = f"/v1/compliance{path}?{urlencode(query, doseq=True)}"
    status, more, body = records.answer(target, headers)
    return (status, json.loads(body)) if status == 200 else (status, more)


def read(records, path, name, place, after, **query):
    """Return everything of a list, page by page."""
    found, more = [], {}
    while True:
        status, page = get(records, path, **query, **more)
        assert status == 200
        found += page[name]
        if not page.get("has_more", page.get("next_page")):
            return found
        more = {after: page[place]}


def test_the_records_come_in_pages():
    records = sim.Records(KEY)
    use = sim.used("search", {"q": "x"})
    talk = [
        sim.message("user", NOW, sim.text("one"), files=[{"filename": "a.pdf"}]),
        sim.message("assistant", NOW, use, sim.returned(use, "found")),
        sim.message("user", NOW + timedelta(minutes=1), sim.text("two")),
    ]
    chats = [
        records.add_chat(PERSON, *talk, updated_at=sim.stamp(NOW - timedelta(minutes=n)))
        for n in range(5)
    ]
    local = [records.add_session("local", PERSON, *talk) for _ in range(5)]
    records.add_session("remote", None, *talk)
    records.most = 2
    listed = read(records, "/apps/chats", "data", "last_id", "after_id", order_by="updated_at")
    assert [one["id"] for one in listed] == chats[::-1]  # the oldest change first
    path = f"/apps/chats/{chats[0]}/messages"
    assert read(records, path, "chat_messages", "last_id", "after_id") == talk
    sessions = read(records, "/apps/sessions/local", "data", "next_page", "page")
    assert {one["id"] for one in sessions} == {*local}
    path = f"/apps/sessions/local/{local[0]}/messages"
    assert read(records, path, "data", "next_page", "page") == talk
    status, remote = get(records, "/apps/sessions/remote")
    assert status == 200 and remote["data"][0]["user"] is None
    later = {"updated_at.gte": sim.stamp(NOW + timedelta(hours=1))}
    assert get(records, "/apps/sessions/local", **later)[1]["data"] == []
    old = {"order_by": "updated_at", "updated_at.gte": "2020-01-01T00:00:00Z"}
    assert get(records, "/apps/sessions/remote", **old)[0] == 400
    records.chats[0]["deleted_at"] = sim.stamp(NOW)
    assert get(records, f"/apps/chats/{chats[0]}/messages")[1]["chat_messages"] == []


def test_the_activities_go_both_ways():
    records = sim.Records(KEY)
    names = [records.add_activity("a", NOW + timedelta(minutes=n)) for n in range(5)]
    records.add_activity("b", NOW)
    records.most = 2
    kinds = {"activity_types[]": ["a"]}
    found = read(records, "/activities", "data", "last_id", "after_id", **kinds)
    assert [one["id"] for one in found] == names[::-1]
    page = get(records, "/activities", before_id=names[0], **kinds)[1]
    assert [one["id"] for one in page["data"]] == [names[2], names[1]] and page["has_more"]
    page = get(records, "/activities", before_id=page["first_id"], **kinds)[1]
    assert [one["id"] for one in page["data"]] == [names[4], names[3]] and not page["has_more"]
    page = get(records, "/activities", before_id=page["first_id"], **kinds)[1]
    assert page == {"data": [], "has_more": False, "first_id": None, "last_id": None}


def test_the_records_refuse_and_break():
    records = sim.Records(KEY)
    records.problems = [sim.Wrong(429, retry_after="3"), sim.Wrong(500, x_should_retry="false")]
    assert get(records, "/activities") == (429, {"retry-after": "3"})
    assert get(records, "/activities") == (500, {"x-should-retry": "false"})
    assert get(records, "/activities")[0] == 200
    assert get(records, "/activities", HEADERS | {"x-api-key": "other"})[0] == 401
    assert get(records, "/activities", {"x-api-key": KEY})[0] == 400
    assert get(records, "/apps/chats", order_by="updated_at", after_id="x")[0] == 400
    assert get(records, "/apps/chats/claude_chat_1/messages")[0] == 404
    assert get(records, "/apps/sessions/local/clls_1/messages")[0] == 404
    assert get(records, "/users")[0] == 404
    with records.serve() as address:
        assert address.startswith("http://127.0.0.1:")
    assert len(records.asked) == 9
