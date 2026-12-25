-- The full content behind the events of an incident. The content itself is encrypted in the
-- object store, under evidence/<tenant_id>/<evidence_id>. This table never holds any of it.

-- While wrapped_key is set, there can be an object. So the key is taken away only after the
-- object is gone, or together with the right to read it (deleted).
-- There is no foreign key to incidents on purpose: an incident can go first. The rows without
-- one are how the store worker finds the objects that it still has to delete.
CREATE TABLE evidence (
    tenant_id   text        NOT NULL,
    evidence_id text        NOT NULL CHECK (evidence_id ~ '^evd_[0-7][0-9A-HJKMNP-TV-Z]{25}$'),
    incident_id text        NOT NULL,
    event_id    text        NOT NULL,
    user_id     text        NOT NULL, -- whose event it is
    device_id   text        NOT NULL, -- only this device can answer
    status      text        NOT NULL DEFAULT 'wanted'
        CHECK (status IN ('wanted', 'stored', 'not_held', 'deleted')),
    kind        text        CHECK (kind IN ('input', 'answer', 'message')),
    size        integer     CHECK (size >= 0), -- bytes of the text
    cut         boolean, -- the edge kept only the beginning
    wrapped_key bytea       CHECK (length(wrapped_key) = 68), -- key number, nonce, encrypted key
    wanted_at   timestamptz NOT NULL DEFAULT now(),
    stored_at   timestamptz,
    PRIMARY KEY (tenant_id, evidence_id),
    UNIQUE (tenant_id, event_id, incident_id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users,
    FOREIGN KEY (tenant_id, device_id) REFERENCES devices,
    CHECK (status <> 'stored' OR (kind IS NOT NULL AND size IS NOT NULL AND cut IS NOT NULL
        AND wrapped_key IS NOT NULL AND stored_at IS NOT NULL))
);
CREATE INDEX evidence_of_incident ON evidence (tenant_id, incident_id);
CREATE INDEX evidence_waiting ON evidence (tenant_id, device_id, wanted_at) WHERE status = 'wanted';

ALTER TABLE evidence ENABLE ROW LEVEL SECURITY;
CREATE POLICY one_company ON evidence USING (tenant_id = current_setting('pharos.tenant_id', true));

GRANT SELECT, INSERT, DELETE ON evidence TO pharos_app;
GRANT UPDATE (status, kind, size, cut, wrapped_key, stored_at) ON evidence TO pharos_app;

-- Which companies have something to tidy up. Without this, the content of a company that
-- sends no events any more would stay forever. It gives away nothing except the IDs.
CREATE FUNCTION tenants_with_old_evidence() RETURNS SETOF text
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        SELECT DISTINCT one.tenant_id FROM public.evidence AS one
        LEFT JOIN public.incidents AS incident USING (tenant_id, incident_id)
        WHERE (one.status = 'wanted' AND one.wanted_at <= now() - interval '7 days')
        OR (one.status = 'not_held' AND one.wrapped_key IS NOT NULL)
        OR one.status = 'deleted'
        OR incident.incident_id IS NULL
        OR GREATEST(incident.last_at, incident.created_at) <= now() - interval '1 year'
    $$;
REVOKE ALL ON FUNCTION tenants_with_old_evidence FROM PUBLIC;
GRANT EXECUTE ON FUNCTION tenants_with_old_evidence TO pharos_app;

-- Who opens evidence is written down before it is read.
ALTER TABLE access_log ADD COLUMN evidence_id text;
ALTER TABLE access_log DROP CONSTRAINT access_log_action_check;
ALTER TABLE access_log ADD CONSTRAINT access_log_action_check
    CHECK (action IN ('list_sessions', 'open_session', 'list_files', 'register_file', 'remove_file',
        'list_reports', 'close_report', 'list_approvals', 'open_approval', 'decide_approval',
        'connect_chat', 'disconnect_chat', 'list_incidents', 'open_incident', 'change_incident',
        'list_stops', 'make_stop', 'lift_stop', 'open_evidence'));
