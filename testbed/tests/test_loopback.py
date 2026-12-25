"""Nothing leaves this machine. 192.0.2.0/24 belongs to nobody (RFC 5737)."""

import asyncio
import http.client
import smtplib
import socket

import pytest

from pharos_testbed import loopback
from pharos_testbed.loopback import OutsideError

OUTSIDE = ("192.0.2.1", 80)


def connect_ex():
    with socket.socket() as one:
        one.connect_ex(OUTSIDE)


def send_a_packet():
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as one:
        one.sendto(b"x", OUTSIDE)


def listen_everywhere():
    with socket.socket() as one:
        one.bind(("", 0))


def ask_a_page():
    http.client.HTTPConnection("news.example.net", timeout=1).request("GET", "/")


async def tcp_with_asyncio():
    await asyncio.open_connection(*OUTSIDE)


async def udp_with_asyncio():
    loop = asyncio.get_running_loop()
    await loop.create_datagram_endpoint(asyncio.DatagramProtocol, remote_addr=OUTSIDE)


@pytest.mark.parametrize(
    "attempt",
    [
        lambda: socket.create_connection(OUTSIDE, timeout=1),
        connect_ex,
        send_a_packet,
        listen_everywhere,
        ask_a_page,
        lambda: socket.gethostbyname("news.example.net"),
        lambda: socket.gethostbyaddr("192.0.2.1"),
        lambda: socket.getaddrinfo("news.example.net", 80),
        lambda: smtplib.SMTP("192.0.2.1", 25, timeout=1),
        lambda: asyncio.run(tcp_with_asyncio()),
        lambda: asyncio.run(udp_with_asyncio()),
    ],
)
def test_the_way_out_is_closed(attempt):
    before = len(loopback.refused)
    with pytest.raises(OutsideError):
        attempt()
    assert len(loopback.refused) > before


def test_this_machine_is_open():
    before = len(loopback.refused)
    with socket.create_server(("127.0.0.1", 0)) as server:
        with socket.create_connection(server.getsockname(), timeout=5):
            pass

        async def go():
            _, writer = await asyncio.open_connection(*server.getsockname())
            writer.close()

        asyncio.run(go())
    assert len(loopback.refused) == before


@pytest.mark.parametrize(
    ("host", "local"),
    [
        ("127.0.0.1", True),
        ("127.8.8.8", True),
        ("::1", True),
        (b"127.0.0.1", True),
        ("localhost", True),
        ("0.0.0.0", False),  # noqa: S104
        ("", False),
        ("127.0.0.1.example.com", False),
        ("10.0.0.1", False),
        (7, False),
    ],
)
def test_what_is_this_machine(host, local):
    assert loopback.is_local(host) is local
