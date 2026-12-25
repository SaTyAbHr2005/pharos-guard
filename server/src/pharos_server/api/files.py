"""Register confidential files, so that Pharos recognises their text."""

from typing import Annotated, Any

from fastapi import APIRouter, Depends, Path, Request
from starlette.exceptions import HTTPException

from ..files import FileError, TooManyError
from ..signin import Person
from .callers import SECURITY, Services, SignedIn, read_body, write_time

router = APIRouter()

MAX_TEXT = 2 << 20  # bytes
FileId = Annotated[str, Path(pattern=r"^[a-z0-9][a-z0-9._-]{0,63}$")]


async def _security(person: SignedIn) -> Person:
    if SECURITY not in person.roles:
        raise HTTPException(403, "Only the security group can do this.")
    return person


FromSecurity = Annotated[Person, Depends(_security)]


@router.put("/files/{file_id}")
async def register_file(
    file_id: FileId, request: Request, person: FromSecurity, outside: Services
) -> dict[str, Any]:
    """Keep the fingerprints of a text. The text itself is not stored and not logged."""
    try:
        text = (await read_body(request, MAX_TEXT)).decode("utf-8")
    except UnicodeDecodeError:
        raise HTTPException(422, "The text is not UTF-8.") from None
    try:
        made = await outside.files.register(person, file_id, text)
    except TooManyError as problem:
        raise HTTPException(409, str(problem)) from None
    except FileError as problem:
        raise HTTPException(422, str(problem)) from None
    return {**made, "added_at": write_time(made["added_at"])}


@router.get("/files")
async def list_files(person: FromSecurity, outside: Services) -> dict[str, Any]:
    """List the registered files of the company."""
    return {
        "files": [
            {
                "file_id": one["file_id"],
                "size": one["size"],
                "added_at": write_time(one["added_at"]),
                "added_by": {"id": one["added_by"], "name": one["name"]},
                "outdated": one["outdated"],
            }
            for one in await outside.files.all(person)
        ]
    }


@router.delete("/files/{file_id}", status_code=204)
async def remove_file(file_id: FileId, person: FromSecurity, outside: Services) -> None:
    """Forget a file and its fingerprints."""
    if not await outside.files.remove(person, file_id):
        raise HTTPException(404, "There is no such file.")
