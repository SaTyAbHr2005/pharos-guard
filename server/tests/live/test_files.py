"""Registered files with the real services: who may use them, and what is kept."""

import asyncio
import os
import random
import time

import asyncpg
import httpx
import pytest
from conftest import dev

from pharos_server.contracts import DetectPart
from pharos_server.database import Database
from pharos_server.detect.documents import fingerprints, key_for
from pharos_server.files import Files

pytestmark = pytest.mark.live
SECRET = dev.environment("api").get(
    "PHAROS_FINGERPRINT_SECRET", os.environ.get("PHAROS_FINGERPRINT_SECRET", "only for tests " * 3)
)
os.environ["PHAROS_FINGERPRINT_SECRET"] = SECRET  # the server of the tests starts later


def words(seed, count=400):
    made = random.Random(f"{seed} {time.time_ns()}")  # noqa: S311 - test data, new each time
    return " ".join(f"quartz{made.randrange(10**6)}" for _ in range(count))


def ask(person, method, path="", content=None):
    headers = {"Authorization": f"Bearer {person.token}"}
    url = f"{person.server.url}/api/v1/files{path}"
    return httpx.request(method, url, headers=headers, content=content, timeout=60)


def detect(device, *texts, partial=False):
    """Return what the comparison with registered files found.

    An answer that is not complete says so, and on a slow machine that is allowed. Then this
    asks again for a limited time. A complete answer is final, also when it found nothing.
    With partial, a finding is enough: for a long text, another detector can be too slow each
    time.
    """
    parts = [{"field": f"/{i}", "kind": "text", "text": one} for i, one in enumerate(texts)]
    until = time.monotonic() + 20
    while True:
        answer = httpx.post(
            device.server.url + "/api/v1/detect",
            json={"schema_version": "1.0", "parts": parts},
            headers={"Authorization": f"Bearer {device.token()}"},
            timeout=30,
        )
        assert answer.status_code == 200, answer.text
        found = [
            (one["location"]["field"], one["note"])
            for one in answer.json()["findings"]
            if one["detector"] == "registered_files"
        ]
        if answer.json()["complete"] or partial and found:
            return found
        assert time.monotonic() < until, f"no complete answer in 20 seconds, only {found}"
        time.sleep(0.5)


def owner(work):
    """Do something in PostgreSQL as its owner."""

    async def run():
        connection = await asyncpg.connect(dev.environment("owner")["PHAROS_DATABASE_OWNER_URL"])
        try:
            return await work(connection)
        finally:
            await connection.close()

    return asyncio.run(run())


@pytest.fixture
def clean(people):
    """Start and end without registered files."""

    def remove():
        for name in ("sam", "gita"):
            for one in ask(people[name], "GET").json()["files"]:
                assert ask(people[name], "DELETE", f"/{one['file_id']}").status_code == 204

    remove()
    yield
    remove()


def test_a_copy_is_found_until_the_file_is_removed(people, clean):
    sam, device = people["sam"], people["priya"].enroll()
    plan, other = words("plan"), words("other")
    assert detect(device, plan) == []
    made = ask(sam, "PUT", "/doc-0001", plan.encode())
    assert made.status_code == 200, made.text
    assert made.json()["file_id"] == "doc-0001" and made.json()["size"] > 100

    part = " ".join(plan.split()[100:140])
    whole, some = "The same text as a registered file", "Parts of a registered file"
    asked = (other, plan.upper().replace(" ", "\n"), f"{other} {part}", "short")
    assert detect(device, *asked) == [("/1", whole), ("/2", some)]

    [listed] = ask(sam, "GET").json()["files"]
    assert listed["added_by"]["name"] == "Sam Test"
    assert (listed["size"], listed["outdated"]) == (made.json()["size"], False)

    ask(sam, "PUT", "/doc-0001", other.encode())  # replaced
    assert detect(device, plan) == []
    assert detect(device, other) == [("/0", whole)]
    assert ask(sam, "DELETE", "/doc-0001").status_code == 204
    assert ask(sam, "DELETE", "/doc-0001").status_code == 404
    assert detect(device, other) == []

    async def left(connection):
        return await connection.fetchval(
            "SELECT count(*) FROM file_fingerprints WHERE tenant_id = $1", sam.tenant_id
        )

    assert owner(left) == 0


def test_only_the_security_group(people, clean):
    ask(people["sam"], "PUT", "/doc-0002", words("x").encode())
    for name in ("priya", "ada", "noor"):
        for method, path in (("GET", ""), ("PUT", "/doc-0002"), ("DELETE", "/doc-0002")):
            answer = ask(people[name], method, path, b"x" if method == "PUT" else None)
            assert answer.status_code == 403
            assert "doc-0002" not in answer.text
    assert len(ask(people["sam"], "GET").json()["files"]) == 1


def test_one_company_cannot_find_the_files_of_another(people, clean):
    sam, gita = people["sam"], people["gita"]
    plan = words("plan of acme")
    ask(sam, "PUT", "/doc-0003", plan.encode())
    theirs = people["noor"].enroll()
    assert ask(gita, "GET").json() == {"files": []}
    assert ask(gita, "DELETE", "/doc-0003").status_code == 404
    assert detect(theirs, plan) == []  # not even with the whole text
    # The same ID in both companies are two files.
    assert ask(gita, "PUT", "/doc-0003", words("of globex").encode()).status_code == 200
    assert detect(theirs, plan) == []
    assert detect(people["priya"].enroll(), plan) == [("/0", "The same text as a registered file")]
    # The same text has other fingerprints there, so a copy of the tables says nothing either.
    ask(gita, "PUT", "/doc-0004", plan.encode())

    async def shared(connection):
        return await connection.fetchval(
            """SELECT count(*) FROM file_fingerprints AS a JOIN file_fingerprints AS b
               ON a.fingerprint = b.fingerprint AND a.tenant_id < b.tenant_id"""
        )

    assert owner(shared) == 0


def test_the_database_separates_companies_by_itself(people, clean):
    sam, gita = people["sam"], people["gita"]
    ask(sam, "PUT", "/doc-0005", words("x").encode())
    tables = ("registered_files", "file_fingerprints")

    async def run():
        connection = await asyncpg.connect(dev.environment("api")["PHAROS_DATABASE_URL"])
        try:
            for table in tables:  # without a company
                assert await connection.fetchval(f"SELECT count(*) FROM {table}") == 0  # noqa: S608
            choose = "SELECT set_config('pharos.tenant_id', $1, false)"
            await connection.execute(choose, gita.tenant_id)
            for table in tables:
                assert await connection.fetchval(f"SELECT count(*) FROM {table}") == 0  # noqa: S608
            assert await connection.execute("DELETE FROM registered_files") == "DELETE 0"
            for command, values in (
                (
                    "INSERT INTO file_fingerprints VALUES ($1, 1, 'doc-0005')",
                    (sam.tenant_id,),
                ),
                ("DELETE FROM file_fingerprints", ()),
                ("UPDATE registered_files SET size = 1", ()),
                ("UPDATE file_fingerprints SET fingerprint = 1", ()),
            ):
                with pytest.raises(asyncpg.InsufficientPrivilegeError):
                    await connection.execute(command, *values)
        finally:
            await connection.close()

    asyncio.run(run())
    assert len(ask(sam, "GET").json()["files"]) == 1


def test_no_text_is_kept_and_every_step_is_written_down(people, clean):
    sam, plan = people["sam"], words("plan")
    ask(sam, "PUT", "/doc-0006", plan.encode())
    ask(sam, "GET")  # only the own file, so nobody else's data was shown
    ask(sam, "DELETE", "/doc-0006")
    ask(sam, "GET")
    ask(sam, "PUT", "/doc-0006", plan.encode())

    async def everything(connection):
        rows = []
        for table in ("registered_files", "file_fingerprints", "access_log"):
            query = f"SELECT * FROM {table} WHERE tenant_id = $1"  # noqa: S608
            rows += [str(tuple(row)) for row in await connection.fetch(query, sam.tenant_id)]
        steps = await connection.fetch(
            """SELECT action FROM access_log WHERE tenant_id = $1 AND file_id = 'doc-0006'
               OR tenant_id = $1 AND action = 'list_files' ORDER BY access_id DESC LIMIT 4""",
            sam.tenant_id,
        )
        return "\n".join(rows), [row["action"] for row in steps]

    kept, steps = owner(everything)
    assert "quartz" not in kept
    assert steps == ["register_file", "list_files", "remove_file", "register_file"]


def test_a_changed_secret_makes_a_file_outdated(people, clean):
    sam, plan = people["sam"], words("plan")
    ask(sam, "PUT", "/doc-0007", plan.encode())

    async def change(connection):
        await connection.execute(
            "UPDATE registered_files SET key_check = '\\x0000000000000000' WHERE tenant_id = $1",
            sam.tenant_id,
        )

    owner(change)
    assert [one["outdated"] for one in ask(sam, "GET").json()["files"]] == [True]
    assert detect(people["priya"].enroll(), plan) == []


def test_bad_texts(people, clean):
    sam = people["sam"]
    for content, status in (
        (b"", 422),
        (b"only a few words", 422),
        (b"\xff" * 100, 422),
        (b"a" * ((2 << 20) + 1), 413),
        (words("zero", 30).replace(" ", "\x00").encode(), 200),
    ):
        answer = ask(sam, "PUT", "/doc-0008", content)
        assert answer.status_code == status, answer.text


def test_a_large_file_and_a_slow_database(people, clean):
    sam, device = people["sam"], people["priya"].enroll()
    large = words("large", 150_000)[: 2 << 20]
    start = time.monotonic()
    made = ask(sam, "PUT", "/doc-0009", large.encode())
    assert made.status_code == 200, made.text
    print(f"\n2 MiB registered in {time.monotonic() - start:.1f} s, {made.json()['size']} rows")
    some = [("/0", "Parts of a registered file")]
    assert detect(device, large[1_000_000:1_100_000], partial=True) == some

    async def run():
        api = Database(dev.environment("api")["PHAROS_DATABASE_URL"])
        await api.open()
        lock = await asyncpg.connect(dev.environment("owner")["PHAROS_DATABASE_OWNER_URL"])
        try:
            files = Files(api, SECRET)
            own = len(fingerprints(large, key_for(SECRET.encode(), sam.tenant_id)))
            assert own == made.json()["size"]
            for size in (1_000, 10_000, 100_000, 1_000_000):
                times, whole = [], 0
                for i in range(40):
                    text = large[i * 7_001 : i * 7_001 + size]
                    part = DetectPart(field="/x", kind="text", text=text)
                    begin = time.perf_counter()
                    found, complete = await files.compare(sam.tenant_id, [part])
                    times.append((time.perf_counter() - begin) * 1000)
                    whole += complete
                    # The comparison's own word. Nothing found, but complete, is a real fault.
                    assert len(found) == 1 or not complete
                times.sort()
                print(f"{size} signs: p50 {times[20]:.0f} ms, p95 {times[38]:.0f} ms, {whole}/40")
            async with lock.transaction():
                await lock.execute("LOCK TABLE registered_files IN ACCESS EXCLUSIVE MODE")
                begin = time.monotonic()
                assert await files.compare(sam.tenant_id, [part]) == ([], False)
                assert time.monotonic() - begin < 1
            assert (await files.compare(people["gita"].tenant_id, [part])) == ([], True)
        finally:
            await lock.close()
            await api.close()

    asyncio.run(run())
