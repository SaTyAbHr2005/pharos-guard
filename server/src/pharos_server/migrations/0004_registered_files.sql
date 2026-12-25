-- Confidential files that a company registered. The text of a file is never stored,
-- only keyed fingerprints of it, and an ID that the company chose.

CREATE TABLE registered_files (
    tenant_id text        NOT NULL,
    file_id   text        NOT NULL CHECK (file_id ~ '^[a-z0-9][a-z0-9._-]{0,63}$'),
    format    smallint    NOT NULL, -- how the fingerprints were made
    key_check bytea       NOT NULL CHECK (length(key_check) = 8), -- which key they were made with
    size      integer     NOT NULL CHECK (size > 0), -- the number of fingerprints
    added_at  timestamptz NOT NULL DEFAULT now(),
    added_by  text        NOT NULL,
    PRIMARY KEY (tenant_id, file_id),
    FOREIGN KEY (tenant_id, added_by) REFERENCES users
);

CREATE TABLE file_fingerprints (
    tenant_id   text   NOT NULL,
    fingerprint bigint NOT NULL CHECK (fingerprint >= 0),
    file_id     text   NOT NULL,
    PRIMARY KEY (tenant_id, fingerprint, file_id),
    FOREIGN KEY (tenant_id, file_id) REFERENCES registered_files ON DELETE CASCADE
);
CREATE INDEX file_fingerprints_of_file ON file_fingerprints (tenant_id, file_id);

ALTER TABLE registered_files ENABLE ROW LEVEL SECURITY;
ALTER TABLE file_fingerprints ENABLE ROW LEVEL SECURITY;
CREATE POLICY one_company ON registered_files USING (tenant_id = current_setting('pharos.tenant_id', true));
CREATE POLICY one_company ON file_fingerprints USING (tenant_id = current_setting('pharos.tenant_id', true));

-- The fingerprints of a file go together with it.
GRANT SELECT, INSERT, DELETE ON registered_files TO pharos_app;
GRANT SELECT, INSERT ON file_fingerprints TO pharos_app;

-- Who registers and removes files is written down like a look at a session.
ALTER TABLE access_log ADD COLUMN file_id text;
ALTER TABLE access_log DROP CONSTRAINT access_log_action_check;
ALTER TABLE access_log ADD CONSTRAINT access_log_action_check
    CHECK (action IN ('list_sessions', 'open_session', 'list_files', 'register_file', 'remove_file'));
