-- What the sequence checker finds. Neither table holds content.

-- Events that fit one step of a sequence rule. They wait here for the other steps.
CREATE TABLE sequence_events (
    tenant_id       text        NOT NULL,
    user_id         text        NOT NULL,
    rule            text        NOT NULL, -- with its version, such as leak.other_agent@1
    step            smallint    NOT NULL,
    event_id        text        NOT NULL,
    action_id       text        NOT NULL,
    session_id      text        NOT NULL,
    at              timestamptz NOT NULL,
    device_sequence bigint      NOT NULL,
    stored_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, rule, step, event_id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users
);
CREATE INDEX sequence_events_of_user ON sequence_events (tenant_id, user_id, rule, at);
CREATE INDEX sequence_events_old ON sequence_events (tenant_id, stored_at);

-- One attack is one incident, also when several rules fit. M20 adds the owner,
-- the status, notes and evidence.
CREATE TABLE incidents (
    tenant_id   text        NOT NULL,
    incident_id text        NOT NULL CHECK (incident_id ~ '^inc_[0-7][0-9A-HJKMNP-TV-Z]{25}$'),
    user_id     text        NOT NULL, -- a session belongs to its ID and its person
    rules       text[]      NOT NULL,
    severity    text        NOT NULL CHECK (severity IN ('low', 'medium', 'high', 'critical')),
    session_ids text[]      NOT NULL,
    event_ids   text[]      NOT NULL,
    first_at    timestamptz NOT NULL,
    last_at     timestamptz NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, incident_id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users
);
CREATE INDEX incidents_of_user ON incidents (tenant_id, user_id, last_at);

ALTER TABLE sequence_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE incidents ENABLE ROW LEVEL SECURITY;
CREATE POLICY one_company ON sequence_events USING (tenant_id = current_setting('pharos.tenant_id', true));
CREATE POLICY one_company ON incidents USING (tenant_id = current_setting('pharos.tenant_id', true));

GRANT SELECT, INSERT, DELETE ON sequence_events TO pharos_app;
GRANT SELECT, INSERT ON incidents TO pharos_app;
GRANT UPDATE (rules, severity, session_ids, event_ids, first_at, last_at, updated_at) ON incidents TO pharos_app;
