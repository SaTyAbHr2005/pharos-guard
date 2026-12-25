"""Talk to the edge, the part of Pharos that decides (docs/contracts.md, section 13)."""

import base64
import hashlib
import hmac
import http.client
import json
import os
import secrets
import stat
import sys
from pathlib import Path
from typing import Any

_TIME = 5.0  # seconds for one question
_TIME_TO_CONNECT = 1.0  # Windows tries a closed port again and again
_MAX_MESSAGE = 1 << 20  # the edge takes no more
_MAX_ANSWER = 4 << 20
_MAX_FILE = 4 << 20


class EdgeError(Exception):
    """There is no verdict, so nobody checked the action."""


class RefusedError(EdgeError):
    """The edge runs, but it does not take this message. No risk rule helps here."""


class Edge:
    """The edge of the current person on this machine."""

    def __init__(self, folder: Path | None = None) -> None:
        self.folder = folder or _home() / ".pharos"

    def ask(self, action: dict[str, Any]) -> dict[str, Any]:
        """Send one action and return the verdict."""
        try:
            port = json.loads(self._read("settings.json"))["port"]
            token = self._read("token").decode("ascii")
            action["actor"]["device_id"] = self._read("device").decode("ascii")
            body = json.dumps(action, ensure_ascii=False, allow_nan=False).encode()
            if len(body) > _MAX_MESSAGE:
                raise RefusedError("the message is too large")
            verdict = _exchange(port, token, body)
            if verdict["action_id"] != action["action_id"]:
                raise RefusedError("the verdict is about another action")
            if verdict["decision"] not in ("allow", "transform", "deny"):
                raise RefusedError("the verdict cannot be understood")
        except EdgeError:
            raise
        except (OSError, ValueError, KeyError, TypeError, http.client.HTTPException) as problem:
            # Its text can hold a path or a part of the message.
            raise EdgeError("Pharos does not answer") from problem
        return verdict

    def mark_missed(self, session: str) -> None:
        """Remember that a session read something that nobody saw."""
        below = self.folder / "missed"
        below.mkdir(mode=0o700, parents=True, exist_ok=True)
        (below / session).touch(mode=0o600)

    def has_stops(self) -> bool:
        """Say whether the security team stopped something, as far as this computer knows.

        This is for the time without an edge. Nobody checks the signature or whom the stop is
        about here, because the answer only makes things stricter.
        """
        try:
            payload = json.loads(self._read("orders.json"))["payload"]
            return bool(json.loads(base64.b64decode(payload))["stops"])
        except FileNotFoundError:
            return False
        except (EdgeError, OSError, ValueError, KeyError, TypeError):
            return True

    def _read(self, name: str) -> bytes:
        path = self.folder / name
        if sys.platform != "win32":
            for place in (self.folder, path):
                info = place.lstat()
                if info.st_uid != os.getuid() or info.st_mode & 0o077 or stat.S_ISLNK(info.st_mode):
                    raise EdgeError(f"{name}: other people can change it")
        with path.open("rb") as file:
            return file.read(_MAX_FILE)


def _exchange(port: int, token: str, body: bytes) -> dict[str, Any]:
    connection = http.client.HTTPConnection("127.0.0.1", port, timeout=_TIME_TO_CONNECT)
    try:
        connection.connect()
        connection.sock.settimeout(_TIME)
        # Everything goes over this one line. A second one could lead to another program.
        connection.auto_open = 0
        nonce = secrets.token_hex(16)
        connection.request("GET", "/v1/hello", headers={"Pharos-Nonce": nonce})
        proof = hmac.new(token.encode(), f"pharos-edge hello\n{nonce}".encode(), hashlib.sha256)
        if not hmac.compare_digest(_answer(connection), proof.hexdigest().encode()):
            raise EdgeError("another program uses the port of Pharos")
        headers = {"Authorization": f"Bearer {token}", "Content-Type": "application/json"}
        connection.request("POST", "/v1/decide", body=body, headers=headers)
        return json.loads(_answer(connection))
    finally:
        connection.close()


def _answer(connection: http.client.HTTPConnection) -> bytes:
    response = connection.getresponse()
    data = response.read(_MAX_ANSWER)
    if response.status != http.client.OK or response.read(1):
        raise RefusedError("Pharos refused the message")
    return data


def _home() -> Path:
    """Ask the system, because a program can change the environment of the ones it starts."""
    if sys.platform != "win32":
        import pwd

        return Path(pwd.getpwuid(os.getuid()).pw_dir)
    import ctypes
    from ctypes import wintypes

    shell = ctypes.WinDLL("shell32", use_last_error=True).SHGetFolderPathW
    shell.argtypes = [wintypes.HWND, ctypes.c_int, wintypes.HANDLE, wintypes.DWORD, wintypes.LPWSTR]
    path = ctypes.create_unicode_buffer(wintypes.MAX_PATH)
    if shell(None, 40, None, 0, path) != 0:  # 40 is the home folder
        raise EdgeError("the home folder is not known")
    return Path(path.value)


LABELS = ("confidential", "personal_data", "secret", "untrusted_content")
EFFECTS = (
    "read", "fetch_external", "write", "delete", "execute", "send_external",
    "install_package", "change_permissions", "change_persistence", "spend",
)  # fmt: skip
VERSION = "1.0"
