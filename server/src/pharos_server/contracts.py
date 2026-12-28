"""Read and write the messages that every part of Pharos shares.

The JSON Schema files in contracts/schemas are the source of truth. The tests
check that these models accept and refuse the same messages as the schemas.
"""

import hashlib
import json
import re
from datetime import datetime
from typing import Annotated, Any, Literal, Self, TypeVar

import rfc8785
from pydantic import AfterValidator, BaseModel, ConfigDict, Field, ValidationError, model_validator

MAX_DEPTH = 64
MAX_MESSAGE_SIZE = 1 << 20
MAX_BUNDLE_SIZE = 16 << 20
_MAX_SAFE_INTEGER = 2**53 - 1


class ContractError(ValueError):
    """A message breaks the contract. The text never repeats the message's values."""


# Building blocks


def _real_time(value: str) -> str:
    datetime.strptime(value, "%Y-%m-%dT%H:%M:%S.%fZ")
    return value


def _different(values: list[str]) -> list[str]:
    if len(set(values)) != len(values):
        raise ValueError("a value is repeated")
    return values


def _only_true(value: bool) -> bool:
    # Literal[True] would take the number 1 as well.
    if not value:
        raise ValueError("this field is true or missing")
    return value


def _self_or_groups(values: list[str]) -> list[str]:
    if "self" in values and len(values) > 1:
        raise ValueError("self cannot be combined with a group")
    return values


_ULID = "[0-7][0-9A-HJKMNP-TV-Z]{25}"

Time = Annotated[
    str,
    Field(pattern=r"^20[0-9]{2}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{3}Z$"),
    AfterValidator(_real_time),
]
TenantId = Annotated[str, Field(pattern=f"^ten_(local|{_ULID})$")]
UserId = Annotated[str, Field(pattern=f"^usr_(local|{_ULID})$")]
DeviceId = Annotated[str, Field(pattern=f"^dev_{_ULID}$")]
SessionId = Annotated[str, Field(pattern=f"^ses_{_ULID}$")]
ActionId = Annotated[str, Field(pattern=f"^act_{_ULID}$")]
VerdictId = Annotated[str, Field(pattern=f"^ver_{_ULID}$")]
EventId = Annotated[str, Field(pattern=f"^evt_{_ULID}$")]
FindingId = Annotated[str, Field(pattern=f"^fnd_{_ULID}$")]
ApprovalId = Annotated[str, Field(pattern=f"^apr_{_ULID}$")]
EvidenceId = Annotated[str, Field(pattern=f"^evd_{_ULID}$")]
PolicyId = Annotated[str, Field(max_length=128, pattern=r"^[a-z0-9_]+(\.[a-z0-9_]+)*$")]
PolicyIds = Annotated[list[PolicyId], Field(max_length=1000), AfterValidator(_different)]
Sha256 = Annotated[str, Field(pattern="^sha256:[0-9a-f]{64}$")]
PublicKey = Annotated[str, Field(pattern="^[A-Za-z0-9+/]{43}=$")]
Name = Annotated[str, Field(min_length=1, max_length=256)]
Version = Annotated[str, Field(pattern=r"^1\.(0|[1-9][0-9]{0,3})$")]  # readers accept every 1.x
ShortText = Annotated[str, Field(min_length=1, max_length=300)]
LongText = Annotated[str, Field(min_length=1, max_length=500)]
Pointer = Annotated[str, Field(max_length=1024, pattern="^(/([^~/]|~[01])*)*$")]
PathText = Annotated[str, Field(min_length=1, max_length=8192)]
ConnectorName = Annotated[str, Field(max_length=64, pattern="^[a-z][a-z0-9_]*$")]
Count = Annotated[int, Field(ge=0, le=_MAX_SAFE_INTEGER)]
Number = Annotated[int, Field(ge=1, le=_MAX_SAFE_INTEGER)]
Hours = Annotated[int, Field(ge=1, le=168)]
Milliseconds = Annotated[float, Field(ge=0)]
Groups = Annotated[list[Name], Field(max_length=1000), AfterValidator(_different)]
Approvers = Annotated[
    list[Name],
    Field(min_length=1, max_length=50),
    AfterValidator(_different),
    AfterValidator(_self_or_groups),
]

Checkpoint = Literal[
    "agent_startup", "input", "pre_tool_call", "post_tool_call",
    "agent_shutdown", "pre_model_call", "post_model_call", "output",
]  # fmt: skip
EffectType = Literal[
    "read", "fetch_external", "write", "delete", "execute", "send_external",
    "install_package", "change_permissions", "change_persistence", "spend",
]  # fmt: skip
ToolKind = Literal[
    "shell", "file_read", "file_search", "file_write", "web_fetch",
    "web_search", "mcp_tool", "function", "sub_agent", "other",
]  # fmt: skip
ReasonCode = Literal[
    "policy", "no_matching_policy", "policy_error", "self_protection",
    "unreadable_action", "degraded", "approved", "approval_unavailable",
]  # fmt: skip
Label = Literal["confidential", "personal_data", "secret", "untrusted_content"]
Labels = Annotated[list[Label], AfterValidator(_different)]
Decision = Literal["allow", "transform", "deny"]
ApprovalStatus = Literal["pending", "approved", "rejected", "expired", "used"]
YesNo = Literal["yes", "no", "unknown"]


class _Model(BaseModel):
    # Unknown fields are ignored. "1" is never accepted for 1.
    model_config = ConfigDict(strict=True, frozen=True, extra="ignore", allow_inf_nan=False)


class Contract(_Model):
    """A message that can be sent alone."""


class Session(_Model):
    id: SessionId
    vendor_session_id: Name | None
    parent_session_id: SessionId | None
    sub_agent_id: Name | None


class Actor(_Model):
    user_id: UserId
    device_id: DeviceId
    groups: Groups
    identity_source: Literal["os_user", "enrolled", "vendor"]


class Agent(_Model):
    vendor: Name
    product: Name
    version: Name | None
    connector: ConnectorName


class Target(_Model):
    kind: Literal[
        "path", "domain", "email", "command", "package", "tool", "record", "prompt", "unknown"
    ]
    value: Annotated[str, Field(max_length=8192)]
    labels: Labels


class Effect(_Model):
    type: EffectType
    target: Target
    certainty: Literal["exact", "partial", "unknown"]


Effects = Annotated[list[Effect], Field(max_length=1000)]


# Action


class Declared(_Model):
    effects: Annotated[list[EffectType], Field(min_length=1), AfterValidator(_different)]
    labels: Labels


class Tool(_Model):
    kind: ToolKind
    name: Name
    vendor_call_id: Name | None
    mcp_server: Name | None
    input: dict[str, Any]
    cwd: PathText | None
    declared: Declared | None


class Content(_Model):
    role: Literal["user", "agent", "system", "external"]
    text: str
    mentions: Annotated[list[PathText], Field(max_length=1000)]


class Result(_Model):
    is_error: bool | None
    value: Any
    duration_ms: Count | None


_NEEDS = {  # checkpoint: the parts that must be present. The others must be null.
    "agent_startup": set(),
    "agent_shutdown": set(),
    "input": {"content"},
    "pre_model_call": {"content"},
    "post_model_call": {"content"},
    "output": {"content"},
    "pre_tool_call": {"tool"},
    "post_tool_call": {"tool", "result"},
}


class Action(Contract):
    """What a connector sends to the decision engine."""

    schema_version: Version
    action_id: ActionId
    checkpoint: Checkpoint
    occurred_at: Time
    tenant_id: TenantId
    session: Session
    actor: Actor
    agent: Agent
    tool: Tool | None
    content: Content | None
    result: Result | None
    # Optional, so it may be missing, but it may not be null.
    extensions: dict[ConnectorName, dict[str, Any]] = Field(default_factory=dict)

    @model_validator(mode="after")
    def _parts_match_checkpoint(self) -> Self:
        present = {part for part in ("tool", "content", "result") if getattr(self, part)}
        needed = _NEEDS[self.checkpoint]
        if self.checkpoint == "post_tool_call" and self.result is None:
            needed = {"tool"}  # nobody saw the result, or it was too large
        if present != needed:
            raise ValueError("the parts do not match the checkpoint")
        return self


# Finding


class Location(_Model):
    field: Pointer
    start: Count
    length: Number


class Finding(Contract):
    """What a detector reports. It is information, never a verdict."""

    finding_id: FindingId
    detector: Name
    detector_version: Name
    category: Literal[
        "secret", "personal_data", "confidential_data", "data_leaving", "destructive",
        "hidden_code", "persistence_or_privilege", "package_risk", "resource_abuse",
        "internal_network", "injected_instructions",
    ]  # fmt: skip
    severity: Literal["low", "medium", "high", "critical"]
    confidence: Annotated[float, Field(ge=0, le=1)]
    location: Location | None
    note: ShortText


Findings = Annotated[list[Finding], Field(max_length=1000)]


# Detection


class DetectPart(_Model):
    field: Pointer
    kind: Literal["text", "bash", "powershell", "python", "sql", "path"]
    text: str


class DetectRequest(Contract):
    """What a device asks the detectors."""

    schema_version: Version
    parts: Annotated[list[DetectPart], Field(min_length=1, max_length=50)]


class DetectAnswer(Contract):
    """What the detectors found. It is information, never a verdict."""

    findings: Findings
    effects: Effects
    complete: bool


# Verdict


class VerdictApproval(_Model):
    approvers: Approvers
    approval_id: ApprovalId | None
    url: Annotated[str, Field(min_length=1, max_length=2048)] | None
    expires_at: Time | None


class Transform(_Model):
    target: Literal["tool_input", "tool_result", "content"]
    value: Any
    changes: Annotated[list[ShortText], Field(max_length=1000)]


class Message(_Model):
    what: Annotated[str, Field(min_length=1, max_length=160)]
    why: Annotated[str, Field(min_length=1, max_length=170)]
    next: Annotated[str, Field(min_length=1, max_length=168)]


class Verdict(Contract):
    """The engine's answer to one action."""

    schema_version: Version
    verdict_id: VerdictId
    action_id: ActionId
    decision: Decision
    approval: VerdictApproval | None
    transform: Transform | None
    reason_code: ReasonCode
    message: Message | None
    agent_note: ShortText | None
    policy_ids: PolicyIds
    silent_policy_ids: PolicyIds
    effects: Effects
    findings: Findings
    labels: Labels
    degraded: bool
    decided_by: Literal["edge", "decision_service"]
    bundle_version: Count
    decision_ms: Milliseconds

    @model_validator(mode="after")
    def _parts_match_decision(self) -> Self:
        if self.approval and self.decision != "deny":
            raise ValueError("only a deny can offer approval")
        if self.transform and self.decision == "allow":
            raise ValueError("an allow changes nothing")
        if self.decision == "transform" and not self.transform:
            raise ValueError("a transform needs its new value")
        if self.decision != "allow" and not self.message:
            raise ValueError("the person needs a message")
        if self.decision == "deny" and self.agent_note is None:
            raise ValueError("the agent needs a note")
        final = {"policy_error", "self_protection", "approval_unavailable"}
        if self.reason_code in final and (self.decision != "deny" or self.approval):
            raise ValueError("this reason is always a deny without approval")
        return self


# Event


class EventTool(_Model):
    kind: ToolKind
    name: Name
    mcp_server: Name | None


class EventContent(_Model):
    fingerprint: Annotated[str, Field(pattern="^hmac-sha256:[0-9a-f]{64}$")]
    length: Count
    preview: Annotated[str, Field(max_length=500)] | None
    evidence_id: EvidenceId | None


class EventVerdict(_Model):
    verdict_id: VerdictId
    decision: Decision
    reason_code: ReasonCode
    policy_ids: PolicyIds
    silent_policy_ids: PolicyIds
    approval_id: ApprovalId | None
    degraded: bool
    bundle_version: Count
    decision_ms: Milliseconds


class Outcome(_Model):
    status: Literal["not_run", "succeeded", "failed", "unknown"]
    duration_ms: Count | None


class ApprovalUpdated(_Model):
    approval_id: ApprovalId
    status: ApprovalStatus


class ConnectorChanged(_Model):
    connector: ConnectorName
    change: Literal["installed", "removed", "level_changed"]
    protection_level: Literal["protected", "partly_protected", "monitor_only"]


class EdgeHealth(_Model):
    kind: Literal["heartbeat", "buffer_full", "bundle_rejected", "local_error"]
    events_dropped: Count


class Basis(_Model):
    """What a verdict depended on, and what the rest of the event does not say."""

    labels: Labels
    recent: dict[EffectType, Count]
    asked: Annotated[list[bool], Field(max_length=1000)]
    to_its_subject: bool
    degraded: bool
    removable: Annotated[int, Field(ge=0, le=1000)] | None


_ACTION_EVENTS = {  # event type: its checkpoint, and the parts that must be present
    "session_started": ("agent_startup", ()),
    "prompt_submitted": ("input", ("action_id", "content")),
    "action_decided": ("pre_tool_call", ("action_id", "tool", "content")),
    "action_finished": ("post_tool_call", ("action_id", "tool", "outcome")),
    "output_sent": ("output", ()),
    "session_ended": ("agent_shutdown", ()),
}
_DETAILS = {
    "approval_updated": ApprovalUpdated,
    "connector_changed": ConnectorChanged,
    "edge_health": EdgeHealth,
}


class Event(Contract):
    """The permanent record of something that happened."""

    schema_version: Version
    event_id: EventId
    event_type: Literal[
        "session_started", "prompt_submitted", "action_decided", "action_finished", "output_sent",
        "session_ended", "approval_updated", "connector_changed", "edge_health",
    ]  # fmt: skip
    occurred_at: Time
    received_at: Time | None
    device_sequence: Number
    tenant_id: TenantId
    session: Session | None
    actor: Actor
    agent: Agent | None
    checkpoint: Checkpoint | None
    action_id: ActionId | None
    tool: EventTool | None
    content: EventContent | None
    effects: Effects
    findings: Findings
    labels: Labels
    labels_added: Labels
    verdict: EventVerdict | None
    enforcement: Literal["enforced", "downgraded", "not_enforceable"] | None
    outcome: Outcome | None
    details: ApprovalUpdated | ConnectorChanged | EdgeHealth | None
    # Optional, so it may be missing, but it may not be null.
    basis: Basis = Field(default=None)
    imported: Annotated[bool, AfterValidator(_only_true)] = Field(default=None)

    @model_validator(mode="after")
    def _parts_match_type(self) -> Self:
        if (self.verdict is None) != (self.enforcement is None):
            raise ValueError("verdict and enforcement belong together")
        if self.imported and self.verdict is not None:
            raise ValueError("nobody could stop an imported event")
        if (
            self.event_type in ("prompt_submitted", "action_decided")
            and not self.imported
            and self.verdict is None
        ):
            raise ValueError("this event type needs a verdict")
        if self.event_type in _ACTION_EVENTS:
            checkpoint, needed = _ACTION_EVENTS[self.event_type]
            present = all(getattr(self, part) for part in ("session", "agent", *needed))
            if self.checkpoint != checkpoint or self.details or not present:
                raise ValueError("the parts do not match the event type")
            return self
        parts = ("checkpoint", "action_id", "tool", "content", "verdict", "outcome")
        if any(getattr(self, part) is not None for part in parts):
            raise ValueError("this event type has no action")
        if not isinstance(self.details, _DETAILS[self.event_type]):
            raise ValueError("the details do not match the event type")
        return self


# Approval


class ApprovalDecision(_Model):
    approver: Name
    user_id: UserId
    decision: Literal["approved", "rejected"]
    reason: LongText | None
    decided_at: Time


class Approval(Contract):
    """A request to allow one exact action once."""

    schema_version: Version
    approval_id: ApprovalId
    status: ApprovalStatus
    tenant_id: TenantId
    requested_by: UserId
    session_id: SessionId
    action_id: ActionId
    action_hash: Sha256
    summary: LongText
    policy_ids: PolicyIds
    approvers: Approvers
    decisions: Annotated[list[ApprovalDecision], Field(max_length=50)]
    requested_at: Time
    expires_at: Time
    used_at: Time | None

    @model_validator(mode="after")
    def _use_matches_status(self) -> Self:
        if (self.status == "used") != (self.used_at is not None):
            raise ValueError("used_at belongs to the status used")
        return self


# Abilities


class AbilitySet(_Model):
    sees_prompt: YesNo
    can_block_prompt: YesNo
    can_block_tool_call: YesNo
    can_rewrite_tool_call: YesNo
    can_ask_user: YesNo
    sees_tool_result: YesNo
    can_rewrite_tool_result: YesNo
    covers_all_tools: YesNo
    strict_on_failure: YesNo
    user_cannot_disable: YesNo


class Abilities(Contract):
    """What one connector can do."""

    schema_version: Version
    connector: ConnectorName
    abilities: AbilitySet


# Bundle


class Policy(_Model):
    id: PolicyId
    mode: Literal["enforce", "silent"]
    cedar: Annotated[str, Field(min_length=1, max_length=65536)]


class PathLabel(_Model):
    pattern: Annotated[str, Field(min_length=1, max_length=1024)]
    label: Label


class SensitivityLabel(_Model):
    label_id: Annotated[str, Field(pattern=r"^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$")]
    label: Label


class McpTool(_Model):
    server: Name
    tool: Name
    effects: Annotated[list[EffectType], Field(min_length=1), AfterValidator(_different)]
    labels: Labels


Domain = Annotated[
    str, Field(min_length=1, max_length=255, pattern=r"^(\*\.)?[a-z0-9-]+(\.[a-z0-9-]+)*$")
]


class Settings(_Model):
    trusted_domains: Annotated[list[Domain], Field(max_length=10000), AfterValidator(_different)]
    path_labels: Annotated[list[PathLabel], Field(max_length=10000)]
    mcp_tools: Annotated[list[McpTool], Field(max_length=10000)]
    detector_timeout_ms: Annotated[int, Field(ge=10, le=2000)]
    ask_detectors: bool = True
    sensitivity_labels: Annotated[list[SensitivityLabel], Field(max_length=1000)] = []
    unread_files: Label | None = None
    approval_request_hours: Hours
    approval_use_hours: Hours


class Bundle(Contract):
    """Policies and settings that a device downloads."""

    schema_version: Version
    tenant_id: TenantId
    bundle_version: Number
    created_at: Time
    signing_keys: Annotated[
        list[PublicKey], Field(min_length=1, max_length=10), AfterValidator(_different)
    ]
    policies: Annotated[list[Policy], Field(max_length=10000)]
    settings: Settings


# Reading and writing

C = TypeVar("C", bound=Contract)


def decode(kind: type[C], data: bytes) -> C:
    """Read one message strictly."""
    name = kind.__name__.lower()
    limit = MAX_BUNDLE_SIZE if kind is Bundle else MAX_MESSAGE_SIZE
    if len(data) > limit:
        raise ContractError(f"{name}: larger than {limit} bytes")
    return from_value(kind, parse(name, data))


def from_value(kind: type[C], value: Any) -> C:
    """Check a value that came out of parse, for a message inside another one."""
    name = kind.__name__.lower()
    try:
        return kind.model_validate(value)
    except ValidationError as error:
        # Only the place and the rule are reported. The full error holds values.
        first = error.errors(include_url=False, include_context=False, include_input=False)[0]
        place = "/".join(map(str, first["loc"]))
        problem = f"{name}: /{place} breaks the rule {first['type']!r}"
    raise ContractError(problem)


def encode(message: Contract) -> bytes:
    """Write one message. Fields that were ignored while reading are not written."""
    value = message.model_dump(exclude_unset=True)
    return json.dumps(value, ensure_ascii=False, allow_nan=False).encode()


def parse(name: str, data: bytes) -> Any:
    """Read strict JSON, as every part of Pharos does."""
    try:
        value = json.loads(
            data.decode("utf-8"),
            object_pairs_hook=_unique_names,
            parse_float=_finite,
            parse_int=_integer,
            parse_constant=_refuse,
        )
        _check_tree(value)
    except (ValueError, RecursionError):
        pass
    else:
        return value
    raise ContractError(f"{name}: not strict JSON")


def _unique_names(pairs: list[tuple[str, Any]]) -> dict[str, Any]:
    found = dict(pairs)
    if len(found) != len(pairs):
        raise ValueError("a name is used twice")
    return found


def _finite(literal: str) -> float:
    value = float(literal)
    mantissa = literal.lower().split("e")[0]
    if value in (float("inf"), float("-inf")) or (value == 0 and re.search("[1-9]", mantissa)):
        raise ValueError("a number does not fit in 64 bits")
    return value


def _integer(literal: str) -> int:
    _finite(literal)
    return int(literal)


def _refuse(literal: str) -> None:
    raise ValueError("not a JSON number")


def _check_tree(root: Any) -> None:
    waiting = [(root, 1)]
    while waiting:
        value, depth = waiting.pop()
        if isinstance(value, str):
            value.encode("utf-8")  # fails for half of a surrogate pair
        elif isinstance(value, dict | list):
            if depth > MAX_DEPTH:
                raise ValueError("too many levels")
            children = [*value.keys(), *value.values()] if isinstance(value, dict) else value
            waiting += [(child, depth + 1) for child in children]


# Action hash


def action_hash(action: Action, files: dict[str, str]) -> str:
    """Return the hash that ties an approval to one exact action.

    `files` maps the resolved path of every file the action reads or runs to its hash.
    A ContractError means that the action cannot be approved.
    """
    tool = action.tool
    if tool is None:
        raise ContractError("only a tool call can be approved")
    if not all(re.fullmatch("sha256:[0-9a-f]{64}", value) for value in files.values()):
        raise ContractError("a file has no valid hash")
    parts = {
        "hash_version": 2,
        "tenant_id": action.tenant_id,
        "user_id": action.actor.user_id,
        "agent_product": action.agent.product,
        "tool_kind": tool.kind,
        "tool_name": tool.name,
        "mcp_server": tool.mcp_server,
        "tool_input": tool.input,
        "cwd": tool.cwd,
        # What a developer says about a function decides what Pharos asks.
        "declared": tool.declared
        and {
            "effects": sorted(set(tool.declared.effects)),
            "labels": sorted(set(tool.declared.labels)),
        },
        "files": files,
    }
    try:
        # This library refuses whole numbers beyond 2^53 - 1, which would be rounded.
        canonical = rfc8785.dumps(parts)
    except (ValueError, RecursionError):
        canonical = None
    if canonical is None:
        raise ContractError("the action cannot be written as canonical JSON")
    return f"sha256:{hashlib.sha256(canonical).hexdigest()}"
