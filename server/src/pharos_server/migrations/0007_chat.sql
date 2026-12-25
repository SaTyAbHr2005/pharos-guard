-- Slack accounts that people connected with themselves. The passwords of the chat
-- services are not here. They are only in the file that PHAROS_CHAT_FILE names.

-- One line for each Slack account that somebody connected, or that sent a wrong code.
-- Without a person it only counts the wrong codes.
CREATE TABLE chat_accounts (
    tenant_id     text        NOT NULL REFERENCES tenants,
    team_id       text        NOT NULL CHECK (length(team_id) BETWEEN 1 AND 64),
    slack_user_id text        NOT NULL CHECK (length(slack_user_id) BETWEEN 1 AND 64),
    user_id       text,
    name          text        CHECK (length(name) BETWEEN 1 AND 80), -- as Slack shows it
    connected_at  timestamptz,
    wrong_codes   integer     NOT NULL DEFAULT 0,
    wrong_at      timestamptz, -- the last one
    PRIMARY KEY (tenant_id, team_id, slack_user_id),
    UNIQUE (tenant_id, user_id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users,
    CHECK ((user_id IS NULL) = (connected_at IS NULL)),
    CHECK ((user_id IS NULL) = (name IS NULL))
);

-- The open code of a person, only as a hash. A new code replaces the old one.
CREATE TABLE chat_codes (
    tenant_id  text        NOT NULL,
    user_id    text        NOT NULL,
    code_hash  bytea       NOT NULL CHECK (length(code_hash) = 32),
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, user_id),
    UNIQUE (tenant_id, code_hash),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users
);

ALTER TABLE chat_accounts ENABLE ROW LEVEL SECURITY;
ALTER TABLE chat_codes ENABLE ROW LEVEL SECURITY;
CREATE POLICY one_company ON chat_accounts USING (tenant_id = current_setting('pharos.tenant_id', true));
CREATE POLICY one_company ON chat_codes USING (tenant_id = current_setting('pharos.tenant_id', true));

GRANT SELECT, INSERT, DELETE ON chat_accounts, chat_codes TO pharos_app;
GRANT UPDATE (user_id, name, connected_at, wrong_codes, wrong_at) ON chat_accounts TO pharos_app;
GRANT UPDATE (code_hash, expires_at) ON chat_codes TO pharos_app;

-- Slack does not say in which groups somebody is. So a decision there uses what the last
-- sign-in said, and needs to know how old that is. For the people that are already here,
-- nobody knows, so they have to sign in once more. Of the roles, only the one that may
-- decide for the group "security" is kept.
ALTER TABLE users ADD COLUMN groups_seen_at timestamptz;
ALTER TABLE users ADD COLUMN security_role boolean NOT NULL DEFAULT false;
GRANT UPDATE (groups_seen_at, security_role) ON users TO pharos_app;

-- Connecting and removing an account are written down.
ALTER TABLE access_log DROP CONSTRAINT access_log_action_check;
ALTER TABLE access_log ADD CONSTRAINT access_log_action_check
    CHECK (action IN ('list_sessions', 'open_session', 'list_files', 'register_file', 'remove_file',
        'list_reports', 'close_report', 'list_approvals', 'open_approval', 'decide_approval',
        'connect_chat', 'disconnect_chat'));
