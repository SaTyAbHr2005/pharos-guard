"""Keep a Python process on this machine.

Python tells an audit hook about every connection and every name that it looks
up, before it happens. The hook cannot be removed again. It does not see other
programs, such as the edge, or a C library that calls the system by itself.
"""

import asyncio
import functools
import ipaddress
import sys
from typing import Any

_WITH_ADDRESS = {"socket.connect", "socket.bind", "socket.sendto", "socket.sendmsg"}
_WITH_NAME = {"socket.getaddrinfo", "socket.gethostbyname", "socket.gethostbyaddr"}
refused: list[str] = []  # a library can swallow the error, so a run looks here as well
_on = False


class OutsideError(PermissionError):
    """Something tried to leave this machine."""


def only_loopback() -> None:
    """Refuse every connection that leaves this machine, until the process ends."""
    global _on
    if _on:
        return
    _on = True
    sys.addaudithook(_hook)
    if sys.platform == "win32":
        _watch_proactor()


def _hook(event: str, args: tuple[Any, ...]) -> None:
    if event in _WITH_ADDRESS:
        _check(event, args[1])
    elif event in _WITH_NAME:
        _check(event, (args[0],))
    elif event == "socket.getnameinfo":
        _check(event, args[0])


def _check(event: str, address: Any) -> None:
    # No address means a socket that is connected already, or one inside this machine.
    if not isinstance(address, tuple) or is_local(address[0]):
        return
    refused.append(event)
    raise OutsideError(f"{event}: the pretend company never leaves this machine")


def is_local(host: Any) -> bool:
    """Say whether a host is this machine. Every address of it at once, such as "", is not."""
    if host is None:
        return True  # only getaddrinfo, and the address is checked again when it is used
    if isinstance(host, bytes | bytearray):
        host = host.decode("ascii", "replace")
    if host == "localhost":
        return True
    try:
        return ipaddress.ip_address(host).is_loopback
    except ValueError:
        return False


def _watch_proactor() -> None:
    """On Windows, asyncio connects with ConnectEx, and Python has no audit event for that."""
    kind = asyncio.windows_events.IocpProactor
    for name in ("connect", "sendto"):
        real = getattr(kind, name)

        def checked(
            self: Any, *args: Any, _real: Any = real, _name: str = name, **more: Any
        ) -> Any:
            _check(f"asyncio.{_name}", more.get("addr", args[-1]))
            return _real(self, *args, **more)

        setattr(kind, name, functools.wraps(real)(checked))
