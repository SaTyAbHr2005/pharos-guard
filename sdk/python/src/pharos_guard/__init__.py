"""Protect the functions of an agent with Pharos. See docs/contracts.md, section 15."""

from ._guard import Approval, Does, Guard, Message, PharosBlocked, Session

guard = Guard()

__all__ = ["Approval", "Does", "Guard", "Message", "PharosBlocked", "Session", "guard"]
