"""Sign in and list sessions through the images of the server.

Run it after: py -3.11 scripts/dev.py images
It uses the standard library only.
"""

import json
import sys
import urllib.parse
import urllib.request

import dev

API = "http://127.0.0.1:47617"
DASHBOARD = "http://127.0.0.1:47620"


def main() -> int:
    """Return 0 when a person can sign in and use the API."""
    values = dev.values()
    login = f"http://127.0.0.1:{values['PHAROS_KEYCLOAK_PORT']}/realms/acme"
    form = {
        "client_id": "pharos-test",
        "grant_type": "password",
        "username": "priya",
        "password": values["PHAROS_DEV_PEOPLE_PASSWORD"],
    }
    body = urllib.parse.urlencode(form).encode()
    page = login + "/protocol/openid-connect/token"
    with urllib.request.urlopen(page, body, timeout=20) as answer:  # noqa: S310 - fixed address
        token = json.load(answer)["access_token"]
    request = urllib.request.Request(  # noqa: S310 - fixed address
        API + "/api/v1/sessions?limit=1", headers={"Authorization": f"Bearer {token}"}
    )
    with urllib.request.urlopen(request, timeout=20) as answer:  # noqa: S310
        found = json.load(answer)
    print(f"signed in, {len(found['sessions'])} sessions on the first page")
    # The dashboard has to reach the API, and the API knows the login service.
    company = dev.companies()["acme"]
    start = f"{DASHBOARD}/sign-in/start?company={company}"
    with urllib.request.urlopen(start, timeout=20) as answer:  # noqa: S310
        if "/realms/acme/" not in answer.url:
            print("the dashboard did not lead to the login service, but to", answer.url)
            return 1
    print("the dashboard leads to the login service")
    return 0


if __name__ == "__main__":
    sys.exit(main())
