-- For how long data is kept, requests to delete the data of a person, and a program of its
-- own that deletes. See docs/contracts.md section 14, "How long data is kept".

-- What a company chose. Without a row, the days of the contract count.
CREATE TABLE retention (
    tenant_id text        NOT NULL REFERENCES tenants,
    kind      text        NOT NULL,
    days      integer,    -- null: the days of the contract
    ran_at    timestamptz, -- when the cleaner was done with this kind last
    deleted   bigint,      -- how much went that time
    PRIMARY KEY (tenant_id, kind),
    CHECK (CASE kind
        WHEN 'previews' THEN days BETWEEN 1 AND 30
        WHEN 'events' THEN days BETWEEN 30 AND 3650
        WHEN 'reports' THEN days BETWEEN 30 AND 180
        WHEN 'approvals' THEN days BETWEEN 30 AND 400
        WHEN 'incidents' THEN days BETWEEN 30 AND 365
        WHEN 'access_log' THEN days BETWEEN 365 AND 3650
        WHEN 'people' THEN days BETWEEN 30 AND 3650
        ELSE false END)
);

CREATE TABLE erasures (
    tenant_id   text        NOT NULL,
    erasure_id  text        NOT NULL CHECK (erasure_id ~ '^ers_[0-7][0-9A-HJKMNP-TV-Z]{25}$'),
    user_id     text        NOT NULL, -- whose data
    asked_by    text        NOT NULL,
    asked_at    timestamptz NOT NULL DEFAULT now(),
    note        text        CHECK (length(note) BETWEEN 1 AND 500),
    status      text        NOT NULL DEFAULT 'waiting'
        CHECK (status IN ('waiting', 'withdrawn', 'refused', 'approved', 'done')),
    person_left boolean     NOT NULL DEFAULT false,
    decided_by  text,
    decided_at  timestamptz, -- what the server got until then is deleted
    answer      text        CHECK (length(answer) BETWEEN 10 AND 500),
    first_at    timestamptz, -- the end of the first of two passes
    done_at     timestamptz,
    PRIMARY KEY (tenant_id, erasure_id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users,
    FOREIGN KEY (tenant_id, asked_by) REFERENCES users (tenant_id, user_id),
    FOREIGN KEY (tenant_id, decided_by) REFERENCES users (tenant_id, user_id),
    CHECK (decided_by NOT IN (user_id, asked_by)), -- two people are needed
    CHECK ((status IN ('refused', 'approved', 'done')) = (decided_by IS NOT NULL)),
    CHECK ((decided_by IS NULL) = (decided_at IS NULL)),
    CHECK ((decided_by IS NULL) = (answer IS NULL)),
    CHECK ((status = 'done') = (done_at IS NOT NULL)),
    CHECK (NOT person_left OR status IN ('approved', 'done'))
);
CREATE UNIQUE INDEX erasures_open ON erasures (tenant_id, user_id) WHERE status IN ('waiting', 'approved');
CREATE INDEX erasures_newest ON erasures (tenant_id, asked_at DESC, erasure_id DESC);

ALTER TABLE tenants ADD COLUMN notice_url text CHECK (notice_url ~ '^https://' AND length(notice_url) <= 500);
-- The clock of a device can be wrong. This one is the server's. Of older sessions only the
-- time of the device is known.
ALTER TABLE sessions ADD COLUMN stored_at timestamptz NOT NULL DEFAULT now();
UPDATE sessions SET stored_at = LEAST(now(), last_event_at);
GRANT UPDATE (stored_at) ON sessions TO pharos_app;

-- Everybody whose data a list showed. A single thing names its person in owner_id.
ALTER TABLE access_log ADD COLUMN people text[] NOT NULL DEFAULT '{}';
ALTER TABLE access_log ADD COLUMN erasure_id text;
CREATE INDEX access_log_newest ON access_log (tenant_id, at DESC, access_id DESC);
CREATE INDEX access_log_of_owner ON access_log (tenant_id, owner_id, at DESC) WHERE owner_id IS NOT NULL;
CREATE INDEX access_log_people ON access_log USING gin (people);
ALTER TABLE access_log DROP CONSTRAINT access_log_action_check;
ALTER TABLE access_log ADD CONSTRAINT access_log_action_check
    CHECK (action IN ('list_sessions', 'open_session', 'list_files', 'register_file', 'remove_file',
        'list_reports', 'close_report', 'list_approvals', 'open_approval', 'decide_approval',
        'connect_chat', 'disconnect_chat', 'list_incidents', 'open_incident', 'change_incident',
        'list_stops', 'make_stop', 'lift_stop', 'open_evidence', 'show_access_log', 'find_people',
        'export_own', 'export_person', 'list_erasures', 'ask_erasure', 'withdraw_erasure',
        'decide_erasure'));

ALTER TABLE retention ENABLE ROW LEVEL SECURITY;
ALTER TABLE erasures ENABLE ROW LEVEL SECURITY;
CREATE POLICY one_company ON retention USING (tenant_id = current_setting('pharos.tenant_id', true));
CREATE POLICY one_company ON erasures USING (tenant_id = current_setting('pharos.tenant_id', true));

-- The API can read the log, but never change it. It cannot choose the days.
GRANT SELECT ON access_log, retention TO pharos_app;
GRANT SELECT, INSERT ON erasures TO pharos_app;
GRANT UPDATE (status, person_left, decided_by, decided_at, answer) ON erasures TO pharos_app;

-- The API writes down what people decide, once. Only the cleaner says that something is
-- deleted. The time of a decision is the one of the database: with a time in the future, the
-- store worker would throw away what this person does next. This is a trigger and not a
-- policy, because a policy for updates would also hide decided rows from SELECT ... FOR UPDATE.
CREATE FUNCTION guard_erasure() RETURNS trigger
    LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    IF current_user <> 'pharos_app' THEN
        RETURN NEW;
    END IF;
    IF NEW.first_at IS NOT NULL OR NEW.done_at IS NOT NULL OR NEW.status = 'done' THEN
        RAISE EXCEPTION 'only the cleaner can say this' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'waiting' THEN
            RAISE EXCEPTION 'a new request waits' USING ERRCODE = 'insufficient_privilege';
        END IF;
    ELSIF OLD.status <> 'waiting' THEN
        RAISE EXCEPTION 'this is decided' USING ERRCODE = 'insufficient_privilege';
    ELSIF NEW.decided_at IS NOT NULL THEN
        NEW.decided_at := now();
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER guard BEFORE INSERT OR UPDATE ON erasures
    FOR EACH ROW EXECUTE FUNCTION guard_erasure();

-- The cleaner deletes by these times. The API and the store worker write them, but they can
-- never set them back. Otherwise a fault there would be enough to have something deleted.
CREATE FUNCTION never_back() RETURNS trigger
    LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    IF current_user <> 'pharos_app' THEN
        RETURN NEW;
    END IF;
    IF TG_TABLE_NAME = 'sessions' THEN
        NEW.stored_at := GREATEST(OLD.stored_at, NEW.stored_at);
    ELSIF TG_TABLE_NAME = 'incidents' THEN
        NEW.updated_at := GREATEST(OLD.updated_at, NEW.updated_at);
        IF NEW.closed_at IS NOT NULL THEN
            NEW.closed_at := GREATEST(NEW.closed_at, now());
        END IF;
    ELSE
        NEW.groups_seen_at := GREATEST(OLD.groups_seen_at, NEW.groups_seen_at);
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER never_back BEFORE UPDATE ON sessions FOR EACH ROW EXECUTE FUNCTION never_back();
CREATE TRIGGER never_back BEFORE UPDATE ON incidents FOR EACH ROW EXECUTE FUNCTION never_back();
CREATE TRIGGER never_back BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION never_back();

-- The cleaner. It reads only what it needs to find what is old, and no name, no email and no
-- text. What hangs on a row goes together with it: ON DELETE CASCADE works as the owner.
GRANT SELECT, INSERT (tenant_id, kind, ran_at, deleted), UPDATE (ran_at, deleted) ON retention TO pharos_cleaner;
GRANT SELECT (tenant_id, erasure_id, user_id, status, person_left, asked_at, decided_at, first_at),
    UPDATE (status, first_at, done_at), DELETE ON erasures TO pharos_cleaner;
GRANT SELECT (tenant_id, session_id, user_id, started_at, stored_at), UPDATE (started_at), DELETE
    ON sessions TO pharos_cleaner;
GRANT SELECT (tenant_id, user_id, at), DELETE ON reports TO pharos_cleaner;
GRANT SELECT (tenant_id, requested_by, requested_at), DELETE ON approvals TO pharos_cleaner;
GRANT SELECT (tenant_id, user_id, device_id, status, event_ids, updated_at, closed_at), DELETE ON incidents TO pharos_cleaner;
GRANT SELECT (tenant_id, at), DELETE ON access_log TO pharos_cleaner;
GRANT SELECT (tenant_id, user_id, session_id, stored_at), DELETE ON sequence_events TO pharos_cleaner;
GRANT SELECT (tenant_id, user_id, lifted_at) ON stops TO pharos_cleaner;
GRANT SELECT (tenant_id, user_id, connected_at), DELETE ON chat_accounts TO pharos_cleaner;
GRANT SELECT (tenant_id, user_id), DELETE ON chat_codes TO pharos_cleaner;
GRANT SELECT (tenant_id, user_id, subject, created_at, groups_seen_at),
    UPDATE (subject, name, email, groups, security_role) ON users TO pharos_cleaner;
GRANT SELECT (tenant_id, user_id, device_id, last_seen_at, revoked_at), UPDATE (revoked_at)
    ON devices TO pharos_cleaner;

-- It has to work for every company. It gives away nothing except the IDs.
CREATE FUNCTION all_tenants() RETURNS SETOF text
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS 'SELECT tenant_id FROM public.tenants ORDER BY tenant_id';
REVOKE ALL ON FUNCTION all_tenants FROM PUBLIC;
GRANT EXECUTE ON FUNCTION all_tenants TO pharos_cleaner;
