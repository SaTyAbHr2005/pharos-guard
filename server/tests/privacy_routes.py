"""Which GET routes can show data of another person. A route that is in neither list fails a
test, here without services and in live/test_live_privacy.py with them. Who adds a route has to
decide this, and write a line into the access log when it belongs to the first list."""

from pharos_server.accesslog import LOOKS

# The action that each one writes. The live test opens every one of them.
SHOWS = {
    "/api/v1/sessions": "list_sessions",
    "/api/v1/sessions/{session_id}": "open_session",
    "/api/v1/files": "list_files",
    "/api/v1/reports": "list_reports",
    "/api/v1/approvals": "list_approvals",
    "/api/v1/approvals/{approval_id}": "open_approval",
    "/api/v1/incidents": "list_incidents",
    "/api/v1/incidents/{incident_id}": "open_incident",
    "/api/v1/incidents/{incident_id}/evidence/{evidence_id}": "open_evidence",
    "/api/v1/stops": "list_stops",
    "/api/v1/erasures": "list_erasures",
    "/api/v1/people": "find_people",
    "/api/v1/access-log": "show_access_log",
}
SHOWS_NOBODY = {
    "/health/live": "says only that it runs",
    "/health/ready": "says only that it runs",
    "/api/v1/companies/{tenant_id}/sign-in": "the address of the login service",
    "/api/v1/bundles/latest": "the policies, for a device",
    "/api/v1/me": "only the caller",
    "/api/v1/me/activity": "only the caller",
    "/api/v1/me/looks": "only the caller, and it does not say who looked",
    "/api/v1/chat-account": "only the caller",
    "/api/v1/overview": "numbers of the company, without people",
    "/api/v1/agents": "numbers of devices, without people",
    "/api/v1/retention": "days and numbers, without people",
    "/api/v1/data-map": "numbers of sessions and actions, without people",
    "/api/v1/policies": "the policies of the company",
    "/api/v1/policies/versions": "the older sets, without people",
    "/api/v1/policies/silent": "numbers without people. It writes the line silent_results",
    "/api/v1/vendors": "numbers and names of tools, without people",
    "/api/v1/policy-templates": "templates and names of agents and groups",
    "/api/v1/policy-changes": "only who worked on a change",
    "/api/v1/policy-changes/{change_id}": "only who worked on a change",
}


def routes(app):
    """Return every method and path of the API."""
    found = set()
    for one in app.routes:
        # A router that was added as a whole, or a single endpoint
        inside = one.original_router.routes if hasattr(one, "original_router") else [one]
        prefix = one.include_context.prefix if hasattr(one, "original_router") else ""
        for route in inside:
            assert hasattr(route, "methods"), f"an endpoint of an unknown kind: {route}"
            found |= {(method, prefix + route.path) for method in route.methods - {"HEAD"}}
    return found


def check(app):
    """Fail when nobody decided about a route."""
    reads = {path for method, path in routes(app) if method == "GET"}
    assert reads, "no routes were found"
    unknown = reads - SHOWS.keys() - SHOWS_NOBODY.keys()
    assert not unknown, f"add these to tests/privacy_routes.py: {sorted(unknown)}"
    assert not SHOWS.keys() - reads, "a route is gone"
    assert set(SHOWS.values()) <= LOOKS.keys()
