-- Changes of policies in the dashboard. See docs/contracts.md section 14, "Changes of policies".
-- 0001_first.sql says that the API cannot publish policies. From here on it can, but only what
-- two different people decided. The end of this file checks that a second time.

CREATE TABLE policy_changes (
    tenant_id       text        NOT NULL REFERENCES tenants,
    change_id       text        NOT NULL CHECK (change_id ~ '^chg_[0-7][0-9A-HJKMNP-TV-Z]{25}$'),
    kind            text        NOT NULL CHECK (kind IN ('set', 'remove', 'restore')),
    policy_id       text        CHECK (length(policy_id) BETWEEN 1 AND 128),
    title           text        NOT NULL CHECK (length(title) BETWEEN 1 AND 100),
    mode            text        CHECK (mode IN ('enforce', 'silent')),
    cedar           text        CHECK (length(cedar) BETWEEN 1 AND 65536),
    form            jsonb       CHECK (octet_length(form::text) <= 1000000),
    restore_version bigint,
    note            text        NOT NULL CHECK (length(note) BETWEEN 10 AND 500),
    base            text        NOT NULL CHECK (base ~ '^[0-9a-f]{64}$'), -- the hash of what it replaces
    revision        integer     NOT NULL DEFAULT 1, -- goes up with each new content
    status          text        NOT NULL DEFAULT 'draft'
        CHECK (status IN ('draft', 'waiting', 'withdrawn', 'refused', 'published')),
    made_by         text        NOT NULL,
    made_at         timestamptz NOT NULL DEFAULT now(),
    sent_at         timestamptz,
    test            jsonb       CHECK (octet_length(test::text) <= 100000), -- of exactly this content
    decided_by      text,
    decided_at      timestamptz,
    answer          text        CHECK (length(answer) BETWEEN 1 AND 500),
    before          jsonb       CHECK (octet_length(before::text) <= 67108864), -- as it was then
    after           jsonb       CHECK (octet_length(after::text) <= 67108864),
    bundle_version  bigint,
    PRIMARY KEY (tenant_id, change_id),
    UNIQUE (tenant_id, bundle_version),
    FOREIGN KEY (tenant_id, made_by) REFERENCES users (tenant_id, user_id),
    FOREIGN KEY (tenant_id, decided_by) REFERENCES users (tenant_id, user_id),
    FOREIGN KEY (tenant_id, restore_version) REFERENCES bundles (tenant_id, bundle_version),
    -- A published change has its bundle. The change is written first, so this waits for the end.
    FOREIGN KEY (tenant_id, bundle_version) REFERENCES bundles (tenant_id, bundle_version)
        DEFERRABLE INITIALLY DEFERRED,
    CHECK (CASE kind
        WHEN 'set' THEN policy_id IS NOT NULL AND mode IS NOT NULL AND cedar IS NOT NULL
            AND restore_version IS NULL
        WHEN 'remove' THEN policy_id IS NOT NULL AND mode IS NULL AND cedar IS NULL
            AND form IS NULL AND restore_version IS NULL
        ELSE restore_version IS NOT NULL AND policy_id IS NULL AND mode IS NULL AND cedar IS NULL
            AND form IS NULL END),
    CHECK (decided_by <> made_by), -- two people are needed
    CHECK (status NOT IN ('waiting', 'refused', 'published') OR sent_at IS NOT NULL),
    CHECK (status <> 'draft' OR sent_at IS NULL),
    CHECK ((status IN ('refused', 'published')) = (decided_by IS NOT NULL)),
    CHECK ((decided_by IS NULL) = (decided_at IS NULL)),
    CHECK ((decided_by IS NULL) = (before IS NULL)),
    CHECK ((decided_by IS NULL) = (after IS NULL)),
    CHECK (decided_by IS NOT NULL OR answer IS NULL),
    CHECK (status <> 'refused' OR (answer IS NOT NULL AND length(answer) >= 10)),
    CHECK ((status = 'published') = (bundle_version IS NOT NULL))
);
CREATE INDEX policy_changes_newest ON policy_changes (tenant_id, made_at DESC, change_id DESC);
CREATE INDEX policy_changes_open ON policy_changes (tenant_id, status) WHERE status IN ('draft', 'waiting');

ALTER TABLE policy_changes ENABLE ROW LEVEL SECURITY;
CREATE POLICY one_company ON policy_changes USING (tenant_id = current_setting('pharos.tenant_id', true));

-- A new change is always a draft of now, because the API cannot name the other columns. The
-- times and the revision come from the trigger below.
GRANT SELECT ON policy_changes TO pharos_app;
GRANT INSERT (tenant_id, change_id, kind, policy_id, title, mode, cedar, form, restore_version, note, base, made_by)
    ON policy_changes TO pharos_app;
GRANT UPDATE (kind, policy_id, title, mode, cedar, form, restore_version, note, base, status, test,
    decided_by, answer, before, after, bundle_version) ON policy_changes TO pharos_app;
GRANT INSERT (tenant_id, bundle_version, envelope) ON bundles TO pharos_app;
GRANT INSERT, UPDATE (title, what, why, next) ON policy_words TO pharos_app;

CREATE FUNCTION guard_policy_change() RETURNS trigger
    LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    IF current_user <> 'pharos_app' THEN
        RETURN NEW;
    END IF;
    IF OLD.status NOT IN ('draft', 'waiting') THEN
        RAISE EXCEPTION 'this is decided' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF (NEW.kind, NEW.policy_id, NEW.title, NEW.mode, NEW.cedar, NEW.form, NEW.restore_version,
            NEW.note, NEW.base) IS DISTINCT FROM
        (OLD.kind, OLD.policy_id, OLD.title, OLD.mode, OLD.cedar, OLD.form, OLD.restore_version,
            OLD.note, OLD.base) THEN
        IF OLD.status <> 'draft' OR NEW.status <> 'draft' THEN
            RAISE EXCEPTION 'only a draft can change' USING ERRCODE = 'insufficient_privilege';
        END IF;
        NEW.test := NULL; -- it was about the old content
        NEW.revision := OLD.revision + 1;
    END IF;
    IF NEW.status <> OLD.status THEN
        IF NEW.status = 'waiting' THEN -- it was a draft
            IF NEW.test IS NULL AND NEW.kind <> 'restore' THEN
                RAISE EXCEPTION 'nobody tested this' USING ERRCODE = 'insufficient_privilege';
            END IF;
            NEW.sent_at := now();
        ELSIF NEW.status IN ('refused', 'published') THEN
            IF OLD.status <> 'waiting' THEN
                RAISE EXCEPTION 'nobody sent this' USING ERRCODE = 'insufficient_privilege';
            END IF;
            NEW.decided_at := now();
        ELSIF NEW.status = 'draft' THEN
            RAISE EXCEPTION 'this was sent' USING ERRCODE = 'insufficient_privilege';
        END IF;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER guard BEFORE UPDATE ON policy_changes
    FOR EACH ROW EXECUTE FUNCTION guard_policy_change();

-- The API can only store a bundle in the transaction in which a second person published a
-- change with exactly this number. xmin is the transaction that wrote the row.
CREATE FUNCTION guard_bundle() RETURNS trigger
    LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
    AS $$
BEGIN
    IF current_user = 'pharos_app' AND NOT EXISTS (
        SELECT FROM public.policy_changes AS change
        WHERE change.tenant_id = NEW.tenant_id AND change.bundle_version = NEW.bundle_version
        AND change.status = 'published' AND change.decided_by <> change.made_by
        AND change.decided_at = now() AND change.xmin = pg_current_xact_id()::xid) THEN
        RAISE EXCEPTION 'two people have to decide this' USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER guard BEFORE INSERT ON bundles
    FOR EACH ROW EXECUTE FUNCTION guard_bundle();

-- Who tests a change, or looks at the results of silent policies, is written down.
ALTER TABLE access_log ADD COLUMN change_id text;
ALTER TABLE access_log DROP CONSTRAINT access_log_action_check;
ALTER TABLE access_log ADD CONSTRAINT access_log_action_check
    CHECK (action IN ('list_sessions', 'open_session', 'list_files', 'register_file', 'remove_file',
        'list_reports', 'close_report', 'list_approvals', 'open_approval', 'decide_approval',
        'connect_chat', 'disconnect_chat', 'list_incidents', 'open_incident', 'change_incident',
        'list_stops', 'make_stop', 'lift_stop', 'open_evidence', 'show_access_log', 'find_people',
        'export_own', 'export_person', 'list_erasures', 'ask_erasure', 'withdraw_erasure',
        'decide_erasure', 'test_policy', 'silent_results'));
