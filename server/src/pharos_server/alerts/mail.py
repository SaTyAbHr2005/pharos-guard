"""Send an alert by email, only over TLS.

Each address gets a message of its own. So a wrong address never makes the others get the
alert twice, and nobody sees who else gets it. All of them go over one connection.
"""

import asyncio
import smtplib
import ssl
import time
from collections.abc import Mapping
from concurrent.futures import Executor
from email.message import EmailMessage
from email.policy import SMTP
from email.utils import formatdate
from typing import Any

from ..chat.web import SendError
from .config import EmailSettings
from .message import subject, text

_IMPLICIT = 465  # TLS from the first byte. Every other port has to offer STARTTLS
_STEP = 10.0  # seconds for each answer of the server
_TIME = 60.0  # seconds for all addresses together
_POLICY = SMTP.clone(cte_type="7bit")  # an old server may not take anything else


async def send(
    pool: Executor, settings: EmailSettings, letters: Mapping[str, str], alert: dict[str, Any]
) -> dict[str, SendError | None]:
    """Send it to these addresses, each with its message ID. Return what went wrong for each."""
    results: dict[str, SendError | None] = {
        one: SendError("no answer: TimeoutError") for one in letters
    }
    until = time.monotonic() + _TIME
    work = asyncio.get_running_loop().run_in_executor(
        pool, _talk, settings, letters, alert, results, until
    )
    try:
        async with asyncio.timeout(_TIME):
            await work
    except TimeoutError:  # nobody can end a thread. It stops by itself before the next message
        pass
    return dict(results)


def _talk(
    settings: EmailSettings,
    letters: Mapping[str, str],
    alert: dict[str, Any],
    results: dict[str, SendError | None],
    until: float,
) -> None:
    try:
        client = _connect(settings)
    except Exception as problem:  # noqa: BLE001 - the text can hold what the server said
        results.update(dict.fromkeys(letters, _why(problem)))
        return
    try:
        for address, message_id in letters.items():
            if time.monotonic() > until:
                return
            try:
                client.send_message(
                    write(settings, address, message_id, alert), settings.sender, [address]
                )
                results[address] = None
            except Exception as problem:  # noqa: BLE001 - the same
                results[address] = _why(problem)  # after a lost connection the others fail too
        try:
            client.quit()
        except (smtplib.SMTPException, OSError):
            pass  # the messages are there already
    finally:
        client.close()


def _connect(settings: EmailSettings) -> smtplib.SMTP:
    """Return a connection with TLS and a sign-in. Without TLS the password is never sent."""
    # The default name is the one of this computer, which is nobody's business.
    name = settings.sender.partition("@")[2]
    where = {"host": settings.host, "port": settings.port, "local_hostname": name}
    if settings.port == _IMPLICIT:
        client = smtplib.SMTP_SSL(**where, timeout=_STEP, context=_context())
    else:
        client = smtplib.SMTP(**where, timeout=_STEP)
    try:
        if settings.port != _IMPLICIT:
            client.starttls(context=_context())  # fails when the server does not want to
        client.login(settings.user, settings.password)
    except BaseException:
        client.close()
        raise
    return client


def _context() -> ssl.SSLContext:
    return ssl.create_default_context()  # it checks the certificate and the name


def write(
    settings: EmailSettings, address: str, message_id: str, alert: dict[str, Any]
) -> EmailMessage:
    """Write the message for one address."""
    message = EmailMessage(policy=_POLICY)
    message["From"] = settings.sender
    message["To"] = address
    message["Subject"] = subject(alert)
    message["Date"] = formatdate(usegmt=True)
    # The same in every try, so that a mailbox can see that a message came twice.
    message["Message-ID"] = f"<{message_id}@{settings.sender.partition('@')[2]}>"
    message["Auto-Submitted"] = "auto-generated"  # so nobody's absence note answers it
    message.set_content(text(alert))
    return message


def _why(problem: Exception) -> SendError:
    """Say what went wrong without the text of the server, which can name an address."""
    code = getattr(problem, "smtp_code", None)
    if isinstance(problem, smtplib.SMTPRecipientsRefused):
        code = next(iter(problem.recipients.values()))[0]
    return SendError(type(problem).__name__ + (f", status {code}" if code else ""))
