-- Every table has tenant_id and a row rule. The API sets pharos.tenant_id for
-- each transaction. Without it, current_setting gives NULL and nothing matches.

CREATE TABLE tenants (
    tenant_id  text        PRIMARY KEY CHECK (tenant_id ~ '^ten_[0-7][0-9A-HJKMNP-TV-Z]{25}$'),
    name       text        NOT NULL CHECK (length(name) BETWEEN 1 AND 256),
    issuer     text        NOT NULL UNIQUE, -- it decides the company of a token
    client_id  text        NOT NULL,
    audience   text        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE users (
    tenant_id  text        NOT NULL REFERENCES tenants,
    user_id    text        NOT NULL,
    subject    text        NOT NULL, -- the ID of the person at the login service
    name       text        NOT NULL,
    email      text        NOT NULL,
    groups     text[]      NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, user_id),
    UNIQUE (tenant_id, subject)
);

CREATE TABLE devices (
    tenant_id    text        NOT NULL,
    device_id    text        NOT NULL,
    user_id      text        NOT NULL,
    public_key   bytea       NOT NULL CHECK (length(public_key) = 32),
    enrolled_at  timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz,
    revoked_at   timestamptz,
    PRIMARY KEY (tenant_id, device_id),
    UNIQUE (tenant_id, public_key),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users
);

-- A summary for lists. The events themselves are in ClickHouse. The ID follows from
-- the vendor's own, so a session can go on at another device of the same person.
CREATE TABLE sessions (
    tenant_id         text        NOT NULL,
    session_id        text        NOT NULL,
    parent_session_id text,
    user_id           text        NOT NULL,
    device_ids        text[]      NOT NULL,
    agent             text        NOT NULL,
    started_at        timestamptz NOT NULL,
    last_event_at     timestamptz NOT NULL,
    ended_at          timestamptz,
    stopped           boolean     NOT NULL,
    labels            text[]      NOT NULL,
    PRIMARY KEY (tenant_id, session_id, user_id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users
);
CREATE INDEX sessions_newest ON sessions (tenant_id, last_event_at DESC, session_id DESC);
CREATE INDEX sessions_of_user ON sessions (tenant_id, user_id, last_event_at DESC, session_id DESC);

CREATE TABLE bundles (
    tenant_id      text        NOT NULL REFERENCES tenants,
    bundle_version bigint      NOT NULL CHECK (bundle_version > 0),
    envelope       text        NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, bundle_version)
);

CREATE TABLE access_log (
    tenant_id  text        NOT NULL,
    access_id  bigint      GENERATED ALWAYS AS IDENTITY,
    at         timestamptz NOT NULL DEFAULT now(),
    user_id    text        NOT NULL,
    action     text        NOT NULL CHECK (action IN ('list_sessions', 'open_session')),
    session_id text,
    owner_id   text, -- whose session it is
    reason     text,
    PRIMARY KEY (tenant_id, access_id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users
);

DO $$
DECLARE one text;
BEGIN
    FOREACH one IN ARRAY ARRAY['tenants', 'users', 'devices', 'sessions', 'bundles', 'access_log'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', one);
        EXECUTE format(
            'CREATE POLICY one_company ON %I USING (tenant_id = current_setting(''pharos.tenant_id'', true))', one);
    END LOOP;
END $$;

-- The one question that has to be asked before the company is known. It gives
-- away nothing except the ID.
CREATE FUNCTION tenant_of_issuer(wanted text) RETURNS text
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS 'SELECT tenant_id FROM public.tenants WHERE issuer = wanted';
REVOKE ALL ON FUNCTION tenant_of_issuer FROM PUBLIC;
GRANT EXECUTE ON FUNCTION tenant_of_issuer TO pharos_app;

-- The API cannot publish policies, and it cannot change what is in the log.
GRANT SELECT ON tenants, bundles TO pharos_app;
GRANT SELECT, INSERT ON users, devices, sessions TO pharos_app;
GRANT UPDATE (name, email, groups) ON users TO pharos_app;
GRANT UPDATE (last_seen_at) ON devices TO pharos_app;
GRANT UPDATE (parent_session_id, device_ids, started_at, last_event_at, ended_at, stopped, labels)
    ON sessions TO pharos_app;
GRANT INSERT ON access_log TO pharos_app;
