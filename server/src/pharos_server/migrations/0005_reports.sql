-- People say here that a stop was wrong. A report changes nothing by itself. It holds
-- no preview, and the note comes without its passwords and keys.

CREATE TABLE reports (
    tenant_id   text        NOT NULL,
    report_id   text        NOT NULL CHECK (report_id ~ '^rep_[0-7][0-9A-HJKMNP-TV-Z]{25}$'),
    user_id     text        NOT NULL, -- a session belongs to its ID and its person
    session_id  text        NOT NULL,
    action_id   text        NOT NULL CHECK (action_id ~ '^act_[0-7][0-9A-HJKMNP-TV-Z]{25}$'),
    at          timestamptz NOT NULL DEFAULT now(), -- it stays when the report is sent again
    policy_ids  text[]      NOT NULL CHECK (cardinality(policy_ids) <= 1000),
    reason_code text        NOT NULL CHECK (length(reason_code) BETWEEN 1 AND 64),
    tool_kind   text        CHECK (length(tool_kind) <= 64), -- the three are null for a message
    tool_name   text        CHECK (length(tool_name) <= 256),
    mcp_server  text        CHECK (length(mcp_server) <= 256),
    note        text        CHECK (length(note) BETWEEN 1 AND 500),
    result      text        CHECK (result IN ('policy_changed', 'stop_was_right', 'other')),
    closed_at   timestamptz,
    PRIMARY KEY (tenant_id, report_id),
    UNIQUE (tenant_id, user_id, session_id, action_id),
    FOREIGN KEY (tenant_id, session_id, user_id) REFERENCES sessions ON DELETE CASCADE,
    CHECK ((tool_kind IS NULL) = (tool_name IS NULL)),
    CHECK ((result IS NULL) = (closed_at IS NULL)) -- a report without a result is open
);
CREATE INDEX reports_newest ON reports (tenant_id, at DESC, report_id DESC);
CREATE INDEX reports_of_user ON reports (tenant_id, user_id, at);

ALTER TABLE reports ENABLE ROW LEVEL SECURITY;
CREATE POLICY one_company ON reports USING (tenant_id = current_setting('pharos.tenant_id', true));

-- Whose report it is, and when it was made, never changes.
GRANT SELECT, INSERT, DELETE ON reports TO pharos_app;
GRANT UPDATE (policy_ids, reason_code, note, result, closed_at) ON reports TO pharos_app;

-- Who reads the list or closes a report is written down like a look at a session.
ALTER TABLE access_log ADD COLUMN report_id text;
ALTER TABLE access_log DROP CONSTRAINT access_log_action_check;
ALTER TABLE access_log ADD CONSTRAINT access_log_action_check
    CHECK (action IN ('list_sessions', 'open_session', 'list_files', 'register_file', 'remove_file',
        'list_reports', 'close_report'));
