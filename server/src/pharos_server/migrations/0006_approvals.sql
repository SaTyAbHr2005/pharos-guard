-- Requests to run one exact action once. The database is the only place that knows
-- whether something is approved. No row holds the input of a tool or a text of a file.

CREATE TABLE approvals (
    tenant_id    text        NOT NULL,
    approval_id  text        NOT NULL CHECK (approval_id ~ '^apr_[0-7][0-9A-HJKMNP-TV-Z]{25}$'),
    status       text        NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'approved', 'rejected', 'expired', 'used')),
    requested_by text        NOT NULL,
    device_id    text        NOT NULL, -- only this device can use the approval
    session_id   text        NOT NULL, -- the device names it, and it can be stored later than this row
    action_id    text        NOT NULL,
    action_hash  text        NOT NULL CHECK (action_hash ~ '^sha256:[0-9a-f]{64}$'),
    summary      text        NOT NULL CHECK (length(summary) BETWEEN 1 AND 500),
    context      jsonb       NOT NULL, -- agent, tool, effects, labels and message, for those who decide
    policy_ids   text[]      NOT NULL CHECK (cardinality(policy_ids) <= 1000),
    approvers    text[]      NOT NULL CHECK (cardinality(approvers) BETWEEN 1 AND 50),
    requested_at timestamptz NOT NULL,
    expires_at   timestamptz NOT NULL, -- of the request, and after the last yes of the approval
    used_at      timestamptz,
    PRIMARY KEY (tenant_id, approval_id),
    FOREIGN KEY (tenant_id, requested_by) REFERENCES users,
    FOREIGN KEY (tenant_id, device_id) REFERENCES devices,
    CHECK ((status = 'used') = (used_at IS NOT NULL)),
    CHECK (NOT ('self' = ANY (approvers)) OR cardinality(approvers) = 1)
);
CREATE INDEX approvals_newest ON approvals (tenant_id, requested_at DESC, approval_id DESC);
CREATE INDEX approvals_of_user ON approvals (tenant_id, requested_by, requested_at DESC, approval_id DESC);
CREATE INDEX approvals_of_action ON approvals (tenant_id, requested_by, action_hash, requested_at DESC);
CREATE INDEX approvals_waiting ON approvals (tenant_id, expires_at) WHERE status IN ('pending', 'approved');

-- One row for each group. A person in two of the groups writes two rows with one decision.
CREATE TABLE approval_decisions (
    tenant_id   text        NOT NULL,
    approval_id text        NOT NULL,
    approver    text        NOT NULL,
    user_id     text        NOT NULL,
    decision    text        NOT NULL CHECK (decision IN ('approved', 'rejected')),
    reason      text        CHECK (length(reason) BETWEEN 1 AND 500),
    source      text        NOT NULL CHECK (source IN ('dashboard', 'slack')),
    decided_at  timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, approval_id, approver),
    FOREIGN KEY (tenant_id, approval_id) REFERENCES approvals ON DELETE CASCADE,
    FOREIGN KEY (tenant_id, user_id) REFERENCES users
);
CREATE INDEX approval_decisions_of_user ON approval_decisions (tenant_id, user_id);

-- What the chat worker has to tell. It is written in the same step as the request or
-- the decision, so nothing is lost when a chat is away.
CREATE TABLE approval_news (
    tenant_id   text        NOT NULL,
    news_id     bigint      GENERATED ALWAYS AS IDENTITY,
    approval_id text        NOT NULL,
    approver    text        NOT NULL,
    kind        text        NOT NULL CHECK (kind IN ('requested', 'closed')),
    made_at     timestamptz NOT NULL DEFAULT now(),
    sent_at     timestamptz,
    tries       integer     NOT NULL DEFAULT 0,
    next_try_at timestamptz NOT NULL DEFAULT now(),
    message_ref text, -- where the message is
    PRIMARY KEY (tenant_id, news_id),
    FOREIGN KEY (tenant_id, approval_id) REFERENCES approvals ON DELETE CASCADE
);
CREATE INDEX approval_news_of_approval ON approval_news (tenant_id, approval_id);
CREATE INDEX approval_news_waiting ON approval_news (tenant_id, next_try_at) WHERE sent_at IS NULL;

ALTER TABLE approvals ENABLE ROW LEVEL SECURITY;
ALTER TABLE approval_decisions ENABLE ROW LEVEL SECURITY;
ALTER TABLE approval_news ENABLE ROW LEVEL SECURITY;
CREATE POLICY one_company ON approvals USING (tenant_id = current_setting('pharos.tenant_id', true));
CREATE POLICY one_company ON approval_decisions USING (tenant_id = current_setting('pharos.tenant_id', true));
CREATE POLICY one_company ON approval_news USING (tenant_id = current_setting('pharos.tenant_id', true));

-- What was asked, by whom and for which action never changes. Nor does a decision.
-- Decisions and news go together with their request.
GRANT SELECT, INSERT, DELETE ON approvals TO pharos_app;
GRANT UPDATE (status, expires_at, used_at) ON approvals TO pharos_app;
GRANT SELECT, INSERT ON approval_decisions, approval_news TO pharos_app;
GRANT UPDATE (sent_at, tries, next_try_at, message_ref) ON approval_news TO pharos_app;

-- Who sees the request of somebody else, or decides, is written down.
ALTER TABLE access_log ADD COLUMN approval_id text;
ALTER TABLE access_log DROP CONSTRAINT access_log_action_check;
ALTER TABLE access_log ADD CONSTRAINT access_log_action_check
    CHECK (action IN ('list_sessions', 'open_session', 'list_files', 'register_file', 'remove_file',
        'list_reports', 'close_report', 'list_approvals', 'open_approval', 'decide_approval'));
