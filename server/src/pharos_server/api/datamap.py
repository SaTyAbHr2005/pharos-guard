"""The data map, for a company or for oneself."""

from typing import Annotated, Any

from fastapi import APIRouter, Query

from ..datamap import data_map
from .callers import ADMIN, PRIVACY, SECURITY, Services, SignedIn

router = APIRouter()


@router.get("/data-map")
async def show_data_map(
    person: SignedIn, outside: Services, days: Annotated[int, Query(ge=1, le=90)] = 30
) -> dict[str, Any]:
    """Say which agents touched which kinds of data, and where data went. No names of people."""
    everybody = bool({SECURITY, ADMIN, PRIVACY} & set(person.roles))
    found = await data_map(
        outside.history, person.tenant_id, None if everybody else person.user_id, days
    )
    return {"scope": "company" if everybody else "own", **found}
