"""The data map: which agents touched which kinds of data, and where data went."""

from datetime import UTC, datetime, timedelta
from typing import Any

from .history import History

_LABELS = ("confidential", "personal_data", "secret", "untrusted_content")  # bits 1, 2, 4, 8
_MOST_AGENTS = 50

# Both queries choose the events by the time of the server, because the clock of a device can be
# wrong. They do that before FINAL, so that ClickHouse does not read the texts of old events. An
# event that a device sent again much later then counts for the later day.
# When there are too many groups for the memory, they go to the disk. The user of ClickHouse has
# a limit of 20 seconds and 1 GB.
_AGENTS = """
SELECT agent, count() AS sessions,
    countIf(bitTest(bits, 0)) AS confidential, countIf(bitTest(bits, 1)) AS personal_data,
    countIf(bitTest(bits, 2)) AS secret, countIf(bitTest(bits, 3)) AS untrusted_content
FROM (
    SELECT JSONExtractString(body, 'agent', 'product') AS agent, user_id, session_id,
        groupBitOr(toUInt8(arraySum(
            one -> transform(one,
                ['confidential', 'personal_data', 'secret', 'untrusted_content'], [1, 2, 4, 8], 0),
            arrayDistinct(arrayConcat(
                JSONExtract(body, 'labels', 'Array(String)'),
                JSONExtract(body, 'labels_added', 'Array(String)')))))) AS bits
    FROM pharos.events FINAL
    PREWHERE received_at >= fromUnixTimestamp64Milli({start:Int64}, 'UTC')
    WHERE tenant_id = {tenant_id:String} AND session_id != ''
    AND ({everybody:UInt8} = 1 OR user_id = {user_id:String})
    GROUP BY agent, user_id, session_id
)
GROUP BY agent ORDER BY sessions DESC, agent LIMIT {most:UInt32}
SETTINGS max_bytes_before_external_group_by = 300000000"""
# The places in the effects of one event, as `goals`. A test of a policy uses this, too. Only a
# domain, or the domain of an email address, is a place with a name. '' is one that nobody saw.
PLACES = """    arrayFilter(
        one -> JSONExtractString(one, 'type') IN ('send_external', 'spend'),
        JSONExtractArrayRaw(body, 'effects')) AS sends,
    arrayMap(
        one -> (JSONExtractString(one, 'target', 'kind'),
            lower(splitByChar('@', JSONExtractString(one, 'target', 'value'))[-1])),
        sends) AS targets,
    arrayDistinct(arrayMap(
        one -> multiIf(
            tupleElement(one, 1) = 'package', 'package',
            tupleElement(one, 1) IN ('domain', 'email')
                AND match(tupleElement(one, 2), '^[a-z0-9_.:-]{1,253}$'),
            tupleElement(one, 2), ''),
        targets)) AS goals
"""
# From the inside: each event, then each action, then each place.
# - An event has the places of its effects. '' is such as the target of a tool.
# - An action that was decided and finished is one action. How it finished counts. Without that,
#   the last decision counts. One that was allowed may have run, so it counts as sent.
# - What was imported counts only when nobody checked the same action live. A vendor also lists
#   an action that was stopped.
# - The labels are those before anything was sent. What the answer brought does not count.
_PLACES = (
    """
SELECT *, count() OVER () AS total
FROM (
    SELECT agent, place, sum(ran) AS sent, sum(1 - ran) AS stopped,
        groupBitOr(before) AS bits, max(received) AS last_at
    FROM (
        SELECT argMax(product, turn) AS agent, argMax(goals, turn) AS places,
            argMax(happened, turn) AS ran, groupBitOr(touched) AS before,
            max(received_at) AS received
        FROM (
            SELECT user_id, session_id, received_at, event_type = 'action_finished' AS finished,
                (NOT JSONExtractBool(body, 'imported'), finished, device_sequence) AS turn,
                JSONExtractString(body, 'action_id') AS action,
                JSONExtractString(body, 'agent', 'product') AS product,
                JSONExtractString(body, 'outcome', 'status') != 'not_run' AND (finished
                    OR JSONExtractString(body, 'verdict', 'decision') != 'deny'
                    OR JSONExtractString(body, 'enforcement') = 'not_enforceable') AS happened,
                JSONExtract(body, 'labels', 'Array(String)') AS labels,
                JSONExtract(body, 'labels_added', 'Array(String)') AS added,
                toUInt8(arraySum(
                    one -> transform(one,
                        ['confidential', 'personal_data', 'secret', 'untrusted_content'],
                        [1, 2, 4, 8], 0),
                    arrayDistinct(if(finished,
                        arrayFilter(one -> NOT has(added, one), labels),
                        arrayConcat(labels, added))))) AS touched,
"""  # noqa: S608
    + PLACES
    + """            FROM pharos.events FINAL
            PREWHERE received_at >= fromUnixTimestamp64Milli({start:Int64}, 'UTC')
                AND event_type IN ('action_decided', 'action_finished')
            WHERE tenant_id = {tenant_id:String}
            AND ({everybody:UInt8} = 1 OR user_id = {user_id:String})
        )
        GROUP BY user_id, session_id, action
    )
    ARRAY JOIN places AS place
    GROUP BY agent, place
)
ORDER BY bitAnd(bits, 7) > 0 DESC, last_at DESC, agent, place LIMIT {most:UInt32}
SETTINGS max_bytes_before_external_group_by = 300000000"""
)
MOST_PLACES = 200


async def data_map(
    history: History, tenant_id: str, user_id: str | None, days: int
) -> dict[str, Any]:
    """Return the map of the last days, for a company or for one person. It names nobody."""
    start = datetime.now(UTC) - timedelta(days=days)
    asked = {
        "everybody": int(user_id is None),
        "user_id": user_id or "",
        "start": int(start.timestamp() * 1000),
    }
    agents = await history.find(tenant_id, _AGENTS, **asked, most=_MOST_AGENTS)
    places = await history.find(tenant_id, _PLACES, **asked, most=MOST_PLACES)
    return {
        "from": start.strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3] + "Z",
        "agents": [
            {
                "agent": row["agent"],
                "sessions": int(row["sessions"]),
                "labels": [
                    {"label": label, "sessions": int(row[label])}
                    for label in _LABELS
                    if int(row[label])
                ],
            }
            for row in agents
        ],
        "places": [
            {
                "agent": row["agent"],
                "place": row["place"] or None,
                "labels": [one for bit, one in enumerate(_LABELS) if int(row["bits"]) >> bit & 1],
                "sent": int(row["sent"]),
                "stopped": int(row["stopped"]),
                "last_at": row["last_at"].replace(" ", "T") + "Z",
            }
            for row in places
        ],
        "more_places": int(places[0]["total"]) - len(places) if places else 0,
    }
