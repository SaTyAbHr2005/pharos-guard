"""The client for the object store, against the examples of AWS and a store in memory."""

import asyncio
import hashlib
import logging

import httpx
import pytest

from pharos_server.objects import Objects, StoreError, authorization
from pharos_server.settings import Settings, SettingsError

# The published examples: https://docs.aws.amazon.com/AmazonS3/latest/developerguide/
# sig-v4-header-based-auth.html, read on 25 December 2026. The key pair is the one of the page.
KEY = "AKIAIOSFODNN7" + "EXAMPLE"
SECRET = "wJalrXUtnFEMI/K7MDENG/" + "bPxRfiCYEXAMPLEKEY"
EMPTY = hashlib.sha256(b"").hexdigest()
HOST = {"Host": "examplebucket.s3.amazonaws.com", "x-amz-date": "20130524T000000Z"}


@pytest.mark.parametrize(
    ("method", "path", "query", "headers", "signed", "signature"),
    [
        (
            "GET",
            "/test.txt",
            {},
            {"Range": "bytes=0-9 ", "x-amz-content-sha256": EMPTY},
            "host;range;x-amz-content-sha256;x-amz-date",
            "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41",
        ),
        (
            "PUT",
            "/test$file.text",
            {},
            {
                "Date": "Fri, 24 May 2013 00:00:00 GMT",
                "x-amz-storage-class": "REDUCED_REDUNDANCY",
                "x-amz-content-sha256": hashlib.sha256(b"Welcome to Amazon S3.").hexdigest(),
            },
            "date;host;x-amz-content-sha256;x-amz-date;x-amz-storage-class",
            "98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd",
        ),
        (
            "GET",
            "/",
            {"lifecycle": ""},
            {"x-amz-content-sha256": EMPTY},
            "host;x-amz-content-sha256;x-amz-date",
            "fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543",
        ),
        (
            "GET",
            "/",
            {"prefix": "J", "max-keys": "2"},
            {"x-amz-content-sha256": EMPTY},
            "host;x-amz-content-sha256;x-amz-date",
            "34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7",
        ),
    ],
)
def test_the_signatures_are_those_of_the_examples(method, path, query, headers, signed, signature):
    assert authorization(method, path, HOST | headers, KEY, SECRET, "us-east-1", query) == (
        f"AWS4-HMAC-SHA256 Credential={KEY}/20130524/us-east-1/s3/aws4_request,"
        f"SignedHeaders={signed},Signature={signature}"
    )


def settings(**changes):
    values = {"store_url": "http://127.0.0.1:47614", "store_key": KEY, "store_secret": SECRET}
    return Settings(**(values | changes))


def reply(status, content=b"", **parts):
    """Answer in parts, as a real connection does."""

    async def stream():
        yield content

    return httpx.Response(status, content=stream(), **parts)


class Store:
    """Answers like S3, and refuses a wrong signature."""

    def __init__(self):
        self.objects, self.buckets, self.asked, self.away = {}, {"pharos-evidence"}, [], None

    def __call__(self, request):
        self.asked.append(request)
        if self.away:
            raise self.away
        body, sent = request.read(), request.headers
        names = ("host", "x-amz-content-sha256", "x-amz-date")
        right = authorization(
            request.method, request.url.path, {n: sent[n] for n in names}, KEY, SECRET, "us-east-1"
        )
        good = hashlib.sha256(body).hexdigest() == sent["x-amz-content-sha256"]
        if sent["authorization"] != right or not good:
            return reply(403)
        _, bucket, *rest = request.url.path.split("/", 2)
        if not rest and request.method == "PUT":
            self.buckets.add(bucket)
            return reply(200)
        if bucket not in self.buckets:
            return reply(404, content=b"<Error><Code>NoSuchBucket</Code></Error>")
        if not rest:
            return reply(200)
        if request.method == "PUT":
            self.objects[rest[0]] = body
            return reply(200)
        if request.method == "DELETE":
            self.objects.pop(rest[0], None)
            return reply(204)
        if rest[0] not in self.objects:
            return reply(404, content=b"<Error><Code>NoSuchKey</Code></Error>")
        return reply(200, content=self.objects[rest[0]])


def client(store, **changes):
    return Objects(settings(**changes), httpx.MockTransport(store))


def test_an_object_comes_and_goes():
    store = Store()

    async def work():
        objects = client(store)
        await objects.put("evidence/a/b", b"\0\xffcontent")
        assert await objects.get("evidence/a/b") == b"\0\xffcontent"
        await objects.delete("evidence/a/b")
        await objects.delete("evidence/a/b")
        assert await objects.get("evidence/a/b") is None
        await objects.close()

    asyncio.run(work())
    assert all(not one.url.query for one in store.asked)  # no signature in an address


def test_the_bucket_is_made_once():
    store = Store()
    store.buckets.clear()

    async def work():
        objects = client(store)
        for ask in (objects.get("a"), objects.delete("a"), objects.put("a", b"")):
            with pytest.raises(StoreError, match="404"):  # a wrong bucket is not an empty one
                await ask
        store.asked.clear()
        await objects.make_bucket()
        await objects.make_bucket()

    asyncio.run(work())
    assert [one.method for one in store.asked] == ["HEAD", "PUT", "HEAD"]


@pytest.mark.parametrize(
    "answer",
    [
        reply(302, headers={"location": "http://127.0.0.1:1/other"}),
        reply(200, content=b"x" * ((4 << 20) + 1)),
        reply(403, content=b"content-marker"),
        reply(500),
        httpx.ConnectError("http://127.0.0.1:47614 content-marker"),
        httpx.ReadTimeout("content-marker"),
    ],
)
def test_every_problem_is_an_error_without_details(answer, caplog):
    caplog.set_level(logging.DEBUG)
    asked = []

    def store(request):
        asked.append(request)
        if isinstance(answer, Exception):
            raise answer
        return answer

    with pytest.raises(StoreError) as problem:
        asyncio.run(client(store).get("evidence/secret-name"))
    assert len(asked) == 1  # nobody followed
    said = str(problem.value) + caplog.text
    for private in ("content-marker", "secret-name", "47614", KEY, SECRET):
        assert private not in said


def test_the_address_of_the_store():
    settings(store_url="https://s3.example.com")
    settings(store_url="http://store:8333", store_http_host="store")
    for url, host in (
        ("http://store:8333", ""),
        ("http://s3.example.com", "store"),
        ("http://store.example.com", "store"),
        ("https://s3.example.com/path", ""),
        ("https://user@s3.example.com", ""),
        ("ftp://127.0.0.1", ""),
    ):
        with pytest.raises(SettingsError) as problem:
            settings(store_url=url, store_http_host=host)
        assert url not in str(problem.value)
    for changes in ({"store_key": ""}, {"store_bucket": "a/b"}, {"store_bucket": "../x"}):
        with pytest.raises(SettingsError):
            client(Store(), **changes)
    assert SECRET not in repr(settings())
