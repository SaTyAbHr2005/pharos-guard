"""A small client for any object store that speaks S3. See docs/connectors.md, section 14.

It signs the headers of each request, so no address ever holds a signature. Make the bucket
with: python -m pharos_server.objects
"""

import asyncio
import hashlib
import hmac
import logging
import re
import sys
from collections.abc import Mapping
from datetime import UTC, datetime
from http import HTTPStatus
from urllib.parse import quote

import httpx

from .settings import Settings, SettingsError, read_settings

_TIME = 10.0  # seconds for one request
_MOST = 4 << 20  # bytes of one object. Evidence is much smaller
_BUCKET = re.compile(r"[a-z0-9][a-z0-9-]{1,61}[a-z0-9]")


class StoreError(OSError):
    """The store did not do it. The text holds no address, key or content."""


def authorization(
    method: str,
    path: str,
    headers: Mapping[str, str],
    access_key: str,
    secret: str,
    region: str,
    query: Mapping[str, str] | None = None,
) -> str:
    """Return the header Authorization of AWS Signature Version 4.

    All headers are signed. x-amz-date and x-amz-content-sha256 have to be among them.
    """
    names = {name.lower(): value.strip() for name, value in headers.items()}
    signed = ";".join(sorted(names))
    pairs = sorted((quote(k, safe=""), quote(v, safe="")) for k, v in (query or {}).items())
    request = "\n".join(
        (
            method,
            quote(path, safe="/"),
            "&".join(f"{name}={value}" for name, value in pairs),
            *(f"{name}:{names[name]}" for name in sorted(names)),
            "",
            signed,
            names["x-amz-content-sha256"],
        )
    )
    moment = names["x-amz-date"]
    scope = f"{moment[:8]}/{region}/s3/aws4_request"
    hashed = hashlib.sha256(request.encode()).hexdigest()
    key = ("AWS4" + secret).encode()
    for part in scope.split("/"):
        key = hmac.digest(key, part.encode(), "sha256")
    text = f"AWS4-HMAC-SHA256\n{moment}\n{scope}\n{hashed}"
    signature = hmac.digest(key, text.encode(), "sha256").hex()
    return (
        f"AWS4-HMAC-SHA256 Credential={access_key}/{scope},"
        f"SignedHeaders={signed},Signature={signature}"
    )


class Objects:
    """One bucket."""

    def __init__(
        self, settings: Settings, transport: httpx.AsyncBaseTransport | None = None
    ) -> None:
        settings.need("store_url", "store_bucket", "store_region", "store_key", "store_secret")
        if not _BUCKET.fullmatch(settings.store_bucket):
            raise SettingsError("PHAROS_STORE_BUCKET is not a name for a bucket")
        self._settings = settings
        self._host = httpx.URL(settings.store_url).netloc.decode("ascii")
        # It would write every address into the log. They hold the IDs of evidence.
        logging.getLogger("httpx").setLevel(logging.WARNING)
        self._client = httpx.AsyncClient(
            timeout=httpx.Timeout(_TIME, connect=2),
            follow_redirects=False,
            trust_env=False,
            transport=transport,
        )

    async def close(self) -> None:
        """Close every connection."""
        await self._client.aclose()

    async def put(self, name: str, content: bytes) -> None:
        """Store an object. One with the same name is replaced."""
        status, _ = await self._ask("PUT", name, content)
        _expect(status, HTTPStatus.OK)

    async def get(self, name: str) -> bytes | None:
        """Return an object, or None when there is none."""
        status, content = await self._ask("GET", name)
        if status == HTTPStatus.NOT_FOUND and b"NoSuchBucket" not in content:
            return None
        _expect(status, HTTPStatus.OK)
        return content

    async def delete(self, name: str) -> None:
        """Delete an object. The answer is the same when there is none."""
        status, _ = await self._ask("DELETE", name)
        _expect(status, HTTPStatus.NO_CONTENT)  # 404 would mean that the bucket is wrong

    async def make_bucket(self) -> None:
        """Make the bucket when it is not there."""
        status, _ = await self._ask("HEAD")
        if status == HTTPStatus.NOT_FOUND:
            status, _ = await self._ask("PUT")
        _expect(status, HTTPStatus.OK)

    async def _ask(self, method: str, name: str = "", body: bytes = b"") -> tuple[int, bytes]:
        path = f"/{self._settings.store_bucket}" + (f"/{name}" if name else "")
        headers = {
            "host": self._host,
            "x-amz-content-sha256": hashlib.sha256(body).hexdigest(),
            "x-amz-date": datetime.now(UTC).strftime("%Y%m%dT%H%M%SZ"),
        }
        known = self._settings
        headers["authorization"] = authorization(
            method, path, headers, known.store_key, known.store_secret, known.store_region
        )
        headers["accept-encoding"] = "identity"
        found = bytearray()
        try:
            async with (
                asyncio.timeout(_TIME),
                self._client.stream(
                    method, known.store_url + quote(path, safe="/"), headers=headers, content=body
                ) as answer,
            ):
                async for part in answer.aiter_raw():
                    found += part
                    if len(found) > _MOST:
                        raise StoreError("the answer of the object store is too large")
                return answer.status_code, bytes(found)
        except StoreError:
            raise
        except (httpx.HTTPError, httpx.InvalidURL, OSError) as problem:  # also a TimeoutError
            raise StoreError(f"no answer of the object store: {type(problem).__name__}") from None


def _expect(status: int, fine: int) -> None:
    if status != fine:  # a redirect is an error too
        raise StoreError(f"the object store answered {status}")


async def _main() -> None:
    objects = Objects(read_settings())
    try:
        await objects.make_bucket()
    finally:
        await objects.close()


if __name__ == "__main__":
    try:
        asyncio.run(_main())
    except (SettingsError, StoreError) as problem:
        sys.exit(f"error: {problem}")
    print("the bucket is ready")
