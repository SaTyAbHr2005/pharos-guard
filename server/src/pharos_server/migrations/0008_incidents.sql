-- People work on incidents, and stop sessions and agents. Nothing here holds content.

-- An incident is about a person or about a device.
ALTER TABLE incidents ALTER COLUMN user_id DROP NOT NULL;
ALTER TABLE incidents
    ADD COLUMN device_id text,
    ADD COLUMN status    text NOT NULL DEFAULT 'new' CHECK (status IN ('new', 'working', 'closed')),
    ADD COLUMN result    text CHECK (result IN ('attack', 'mistake', 'false_alarm', 'other')),
    ADD COLUMN owner_id  text, -- who works on it
    ADD COLUMN closed_at timestamptz,
    ADD FOREIGN KEY (tenant_id, device_id) REFERENCES devices,
    ADD FOREIGN KEY (tenant_id, owner_id) REFERENCES users (tenant_id, user_id),
    ADD CHECK ((user_id IS NULL) <> (device_id IS NULL)),
    ADD CHECK ((status = 'closed') = (result IS NOT NULL)),
    ADD CHECK ((status = 'closed') = (closed_at IS NOT NULL)),
    ADD CHECK (owner_id <> user_id);
CREATE INDEX incidents_of_device ON incidents (tenant_id, device_id) WHERE device_id IS NOT NULL;
CREATE INDEX incidents_open ON incidents (tenant_id, created_at) WHERE status <> 'closed';

-- One line for each change and each note.
CREATE TABLE incident_history (
    tenant_id   text        NOT NULL,
    line_id     bigint      GENERATED ALWAYS AS IDENTITY,
    incident_id text        NOT NULL,
    at          timestamptz NOT NULL DEFAULT clock_timestamp(),
    user_id     text, -- null when Pharos did it
    kind        text        NOT NULL CHECK (kind IN ('opened', 'grew', 'status', 'owner', 'note', 'stop',
        'lift', 'evidence_seen', 'reopened')),
    text        text        CHECK (length(text) BETWEEN 1 AND 2000),
    before      text        CHECK (length(before) <= 300),
    after       text        CHECK (length(after) <= 300),
    PRIMARY KEY (tenant_id, line_id),
    FOREIGN KEY (tenant_id, incident_id) REFERENCES incidents ON DELETE CASCADE,
    FOREIGN KEY (tenant_id, user_id) REFERENCES users
);
CREATE INDEX incident_history_of_incident ON incident_history (tenant_id, incident_id, line_id);
INSERT INTO incident_history (tenant_id, incident_id, at, kind, after)
    SELECT tenant_id, incident_id, created_at, 'opened', severity FROM incidents ORDER BY created_at;

-- What the alert worker has to tell. It is written in the same step as the incident.
CREATE TABLE incident_news (
    tenant_id   text        NOT NULL,
    news_id     bigint      GENERATED ALWAYS AS IDENTITY,
    incident_id text        NOT NULL,
    kind        text        NOT NULL CHECK (kind IN ('opened', 'worse', 'reopened')),
    severity    text        NOT NULL CHECK (severity IN ('low', 'medium', 'high', 'critical')),
    made_at     timestamptz NOT NULL DEFAULT now(),
    sent_at     timestamptz,
    tries       integer     NOT NULL DEFAULT 0,
    next_try_at timestamptz NOT NULL DEFAULT now(),
    done        text[]      NOT NULL DEFAULT '{}', -- the destinations that have it
    PRIMARY KEY (tenant_id, news_id),
    FOREIGN KEY (tenant_id, incident_id) REFERENCES incidents ON DELETE CASCADE
);
CREATE INDEX incident_news_of_incident ON incident_news (tenant_id, incident_id);
CREATE INDEX incident_news_waiting ON incident_news (tenant_id, next_try_at);

-- What is stopped. A stop stays when its incident or its session is deleted, so neither is
-- a foreign key: only a person lets something go on.
CREATE TABLE stops (
    tenant_id   text        NOT NULL,
    stop_id     text        NOT NULL CHECK (stop_id ~ '^stp_[0-7][0-9A-HJKMNP-TV-Z]{25}$'),
    kind        text        NOT NULL CHECK (kind IN ('session', 'agent')),
    session_id  text,
    user_id     text, -- null for the whole company
    agent       text        CHECK (length(agent) BETWEEN 1 AND 256),
    reason      text        NOT NULL CHECK (length(reason) BETWEEN 1 AND 300),
    incident_id text,
    made_by     text        NOT NULL,
    made_at     timestamptz NOT NULL DEFAULT now(),
    lifted_by   text,
    lifted_at   timestamptz,
    lift_reason text        CHECK (length(lift_reason) BETWEEN 1 AND 300),
    PRIMARY KEY (tenant_id, stop_id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users,
    FOREIGN KEY (tenant_id, made_by) REFERENCES users (tenant_id, user_id),
    FOREIGN KEY (tenant_id, lifted_by) REFERENCES users (tenant_id, user_id),
    CHECK ((kind = 'session') = (session_id IS NOT NULL)),
    CHECK ((kind = 'agent') = (agent IS NOT NULL)),
    CHECK (kind = 'agent' OR user_id IS NOT NULL),
    CHECK ((lifted_by IS NULL) = (lifted_at IS NULL)),
    CHECK ((lifted_by IS NULL) = (lift_reason IS NULL)),
    CHECK (lifted_by <> user_id) -- nobody lifts a stop about themself
);
CREATE UNIQUE INDEX stops_open ON stops (tenant_id, user_id, kind, session_id, agent)
    NULLS NOT DISTINCT WHERE lifted_at IS NULL;
CREATE INDEX stops_newest ON stops (tenant_id, made_at DESC, stop_id DESC);
CREATE INDEX stops_of_incident ON stops (tenant_id, incident_id) WHERE incident_id IS NOT NULL;

ALTER TABLE incident_history ENABLE ROW LEVEL SECURITY;
ALTER TABLE incident_news ENABLE ROW LEVEL SECURITY;
ALTER TABLE stops ENABLE ROW LEVEL SECURITY;
CREATE POLICY one_company ON incident_history USING (tenant_id = current_setting('pharos.tenant_id', true));
CREATE POLICY one_company ON incident_news USING (tenant_id = current_setting('pharos.tenant_id', true));
CREATE POLICY one_company ON stops USING (tenant_id = current_setting('pharos.tenant_id', true));

-- The history goes only together with its incident, and an incident only after its time.
-- The clock of a device decides last_at, so the day on which it was opened counts as well.
GRANT DELETE ON incidents TO pharos_app;
CREATE POLICY only_old ON incidents AS RESTRICTIVE FOR DELETE TO pharos_app
    USING (GREATEST(last_at, created_at) <= now() - interval '1 year');
GRANT UPDATE (status, result, owner_id, closed_at) ON incidents TO pharos_app;

-- Which companies have something to delete. Without this, the incidents of a company that
-- sends no events any more would stay forever. It gives away nothing except the IDs.
CREATE FUNCTION tenants_with_old_incidents() RETURNS SETOF text
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        SELECT DISTINCT tenant_id FROM public.incidents
        WHERE GREATEST(last_at, created_at) <= now() - interval '1 year'
    $$;
REVOKE ALL ON FUNCTION tenants_with_old_incidents FROM PUBLIC;
GRANT EXECUTE ON FUNCTION tenants_with_old_incidents TO pharos_app;
GRANT SELECT, INSERT ON incident_history, incident_news, stops TO pharos_app;
GRANT UPDATE (sent_at, tries, next_try_at, done) ON incident_news TO pharos_app;
GRANT UPDATE (lifted_by, lifted_at, lift_reason) ON stops TO pharos_app;

-- Evidence is asked for at the device that has the event. Older rows do not say it.
ALTER TABLE sequence_events ADD COLUMN device_id text;

-- For how long the devices of a company keep the full content. 0 is off. Only an operator
-- can change it.
ALTER TABLE tenants ADD COLUMN evidence_hours integer NOT NULL DEFAULT 0
    CHECK (evidence_hours BETWEEN 0 AND 72);

-- The time of the newest orders. The next ones are always newer.
ALTER TABLE devices ADD COLUMN orders_at timestamptz;
GRANT UPDATE (orders_at) ON devices TO pharos_app;

ALTER TABLE access_log ADD COLUMN incident_id text;
ALTER TABLE access_log ADD COLUMN stop_id text;
ALTER TABLE access_log DROP CONSTRAINT access_log_action_check;
ALTER TABLE access_log ADD CONSTRAINT access_log_action_check
    CHECK (action IN ('list_sessions', 'open_session', 'list_files', 'register_file', 'remove_file',
        'list_reports', 'close_report', 'list_approvals', 'open_approval', 'decide_approval',
        'connect_chat', 'disconnect_chat', 'list_incidents', 'open_incident', 'change_incident',
        'list_stops', 'make_stop', 'lift_stop'));
