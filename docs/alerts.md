# Alerts by email and web request

Pharos can send an alert when an incident is opened, becomes more severe or opens again. This page shows how to set it up. The rules are in [contracts.md](contracts.md) section 14.

**Not tested with a real mail provider.** It was tested with a small mail server and a pretend receiver that the tests start themselves.

## What an alert says

| `details` | The alert holds |
|---|---|
| `false` | The severity, the titles of the rules, the number of sessions and events, the time, and a link |
| `true` | Also the name of the person and the agents |

It never holds a preview, a path or content. The subject of an email holds only the severity and the title.

## The file

Copy `deploy/alerts.example.json` to a place outside of the repository and fill it in. The first name is the ID of the company. The empty values have to be filled in, otherwise the worker does not start.

| Field | Meaning |
|---|---|
| `min_severity` | `low`, `medium`, `high` or `critical`. Below it, no alert is sent. When an incident rises to it later, an alert comes then |
| `details` | See above. `false` when left out |
| `email` | One mail server and up to 20 addresses in `to`. Leave it out when you do not use it |
| `webhooks` | Up to 10 addresses that start with `https`, each with a `secret` of 16 to 500 characters. Leave it out when you do not use it |

- Only the person who runs Pharos should be able to read the file.
- An address cannot be there twice, and a web address cannot hold a login.
- Pharos reads the file when it starts. Start the worker again after a change.

A mistake in the file stops the worker. The error names the place and never the value.

## Email

1. Make an account at your mail server that may only send.
2. Set `port` to 465 for TLS from the first byte. With every other port, such as 587, the server has to offer STARTTLS.
3. Fill in `host`, `user`, `password`, `from` and `to`.

Pharos never sends without TLS, and it checks the certificate and the name of the server. For a certificate from your own company, set `SSL_CERT_FILE` to a file with the certificates that you trust.

Each address gets a message of its own. So a wrong address does not make the others get the alert twice, and nobody sees who else gets it.

## Web requests

1. Make a random secret, for example with `python -c "import secrets; print(secrets.token_hex(32))"`.
2. Put it into the file and into your receiver.
3. Let the receiver check the signature before it reads the request.
4. Answer with a status from 200 to 299 within 10 seconds.

Any other status counts as not delivered, a redirect too. With 410 this address does not get this alert again. `Retry-After` is followed, for up to one hour.

The body looks like this:

```json
{
  "type": "opened",
  "incident_id": "inc_01MAH2YB5TW9V7K3M1R8Q0ZC4D",
  "severity": "high",
  "title": "Private data was packed and then something was sent outside",
  "rules": [
    { "id": "leak.packed", "version": 1, "title": "Private data was packed and then something was sent outside" }
  ],
  "sessions": 1,
  "events": 4,
  "first_at": "2026-12-25T17:41:09.120Z",
  "last_at": "2026-12-25T17:58:30.004Z",
  "url": "https://pharos.example.com/incidents/inc_01MAH2YB5TW9V7K3M1R8Q0ZC4D"
}
```

`type` is `opened`, `worse`, `reopened` or `more`. With `details` there are also `person`, which can be null, and `agents`. The numbers are the ones at the time of sending.

### Checking the signature

The header `Pharos-Signature` is `t=<seconds>,v1=<signature>`. The signature covers the time, a point and the body, byte for byte as it arrived. So check it before you parse the JSON. The time stops somebody who recorded a request from sending it again later.

```python
import hashlib
import hmac
import re
import time


def is_from_pharos(secret: str, header: str, body: bytes) -> bool:
    """Check the header Pharos-Signature. body is what arrived, before it is parsed."""
    found = re.fullmatch(r"t=([0-9]{1,12}),v1=([0-9a-f]{64})", header)
    if not found or abs(time.time() - int(found[1])) > 300:
        return False
    made = hmac.new(secret.encode(), found[1].encode() + b"." + body, hashlib.sha256)
    return hmac.compare_digest(made.hexdigest(), found[2])
```

An alert can arrive twice. Use `incident_id` to find the case that you have already.

## Many incidents at once

A company gets at most 20 alerts in 10 minutes, the most severe ones first. When more are waiting, one message says how many more incidents there are. In a web request it has the `type` `more`:

```json
{
  "type": "more",
  "incident_id": null,
  "severity": "critical",
  "title": "12 more incidents",
  "rules": [],
  "sessions": null,
  "events": null,
  "first_at": null,
  "last_at": null,
  "url": "https://pharos.example.com/incidents",
  "more": { "critical": 2, "high": 10 }
}
```

These incidents get no alert of their own. After this message, nothing new is sent for 10 minutes. Then it starts again.

How it works in the table `incident_news`:

- `sent_at` is the time when the first address got a line. The worker counts these times, so the limit also holds after a restart.
- When 20 are reached, all waiting lines get the mark `more:<number of the first line>` in `done`. The first line is then sent for all of them. The others get `infinity` in `next_try_at`, which means that nothing is left to do, and their `sent_at` stays empty.
- `done` also holds a hash of each address that is finished, never the address.

An address that was away gets at most 21 messages in 10 minutes when it is back. The worker keeps this last count in memory only. Run one worker. With two, a few more than 20 can go out.

## Running it

Set `PHAROS_ALERTS_FILE` to the file, `PHAROS_DASHBOARD_URL` to the address of the dashboard and `PHAROS_DATABASE_URL`. The worker is `python -m pharos_server.workers.alerts`. On a computer for development, `scripts/dev.py serve` and `images` start it when `PHAROS_ALERTS_FILE` is set.

## When something does not arrive

The worker tries again after 30 seconds, then with growing pauses of up to 30 minutes. After 24 hours it gives up and writes one line into the log. This also counts for alerts that waited while the worker was not running. The incidents stay in the dashboard.

The log names the company, the place in the file, such as `email 2` or `webhook 1`, and the reason. It never holds an address or a password.

| The log says | Look at |
|---|---|
| `SMTPServerDisconnected`, `TimeoutError` | `host` and `port`, and whether a firewall is in between |
| `SMTPAuthenticationError` | `user` and `password` |
| `SMTPNotSupportedError` | The server offers no STARTTLS or no sign-in on this port |
| `SSLCertVerificationError` | The name in `host`, and who made the certificate |
| `SMTPRecipientsRefused` | This address in `to` |
| `SMTPSenderRefused` | Whether the account may send as `from` |
| `status 401` or `status 403` | The secret in the receiver, and its clock |
| `status 301` to `status 308` | The address. Pharos does not follow to another one |
