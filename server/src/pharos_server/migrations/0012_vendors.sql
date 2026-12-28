-- Vendor clouds. See docs/contracts.md section 14, "Claude apps for Enterprise".
-- The listener on the internet has a user of its own, pharos_vendor (D-076). It can read the
-- policies, the stops and the tables here, and nothing else.

-- A person at a vendor has a device, too, because every event needs one. It has no key, so
-- nobody can sign in with it.
ALTER TABLE devices ADD COLUMN kind text NOT NULL DEFAULT 'edge' CHECK (kind IN ('edge', 'vendor'));
ALTER TABLE devices ALTER COLUMN public_key DROP NOT NULL;
ALTER TABLE devices ADD CHECK ((kind = 'edge') = (public_key IS NOT NULL));

-- The vendor names people by their email address.
CREATE INDEX users_of_email ON users (tenant_id, lower(email)) WHERE email <> '';

-- Which account at a vendor is which person here. An empty vendor_user_id stands for everything
-- that nobody is named for.
CREATE TABLE vendor_people (
    tenant_id      text   NOT NULL,
    vendor         text   NOT NULL CHECK (vendor ~ '^[a-z0-9_]{1,64}$'),
    vendor_user_id text   NOT NULL CHECK (length(vendor_user_id) <= 256),
    user_id        text   NOT NULL,
    device_id      text   NOT NULL,
    sequence       bigint NOT NULL DEFAULT 0, -- the number of the last event of this device
    PRIMARY KEY (tenant_id, vendor, vendor_user_id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users,
    FOREIGN KEY (tenant_id, device_id) REFERENCES devices
);
CREATE INDEX vendor_people_of_user ON vendor_people (tenant_id, user_id);

-- What a session at a vendor has touched, and the keyed hashes of what was let through (D-077).
CREATE TABLE vendor_sessions (
    tenant_id  text        NOT NULL,
    session_id text        NOT NULL,
    user_id    text        NOT NULL,
    vendor     text        NOT NULL,
    product    text        NOT NULL,
    labels     text[]      NOT NULL DEFAULT '{}',
    recent     jsonb       NOT NULL DEFAULT '[]', -- the effects of the last 10 minutes
    passed     jsonb       NOT NULL DEFAULT '[]', -- at most 8 of [number of parts, hash]
    orders_at  timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, session_id),
    FOREIGN KEY (tenant_id, user_id) REFERENCES users
);
CREATE INDEX vendor_sessions_of_user ON vendor_sessions (tenant_id, user_id);
CREATE INDEX vendor_sessions_old ON vendor_sessions (tenant_id, updated_at);

-- The requests of the last 15 minutes, so that each one counts only once.
CREATE TABLE vendor_requests (
    tenant_id   text        NOT NULL REFERENCES tenants,
    vendor      text        NOT NULL,
    request_id  text        NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, vendor, request_id)
);
CREATE INDEX vendor_requests_old ON vendor_requests (tenant_id, received_at);

-- Events wait here until the store worker has moved them into the queue. user_id is there for the
-- cleaner, which must not read an event.
CREATE TABLE vendor_events (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id  text        NOT NULL REFERENCES tenants,
    event      jsonb       NOT NULL CHECK (octet_length(event::text) <= 4194304),
    created_at timestamptz NOT NULL DEFAULT now(),
    user_id    text        GENERATED ALWAYS AS (event -> 'actor' ->> 'user_id') STORED
);
CREATE INDEX vendor_events_next ON vendor_events (tenant_id, id);

-- How a connection is doing. It names no person.
CREATE TABLE vendor_connections (
    tenant_id       text    NOT NULL REFERENCES tenants,
    vendor          text    NOT NULL,
    last_request_at timestamptz,
    last_verdict_ms real,
    day             date, -- in UTC. The numbers are about this day
    requests        integer NOT NULL DEFAULT 0,
    denied          integer NOT NULL DEFAULT 0,
    refused         integer NOT NULL DEFAULT 0,
    unknown_types   integer NOT NULL DEFAULT 0,
    tools_unknown   jsonb   NOT NULL DEFAULT '{}',
    PRIMARY KEY (tenant_id, vendor)
);

-- How far the history worker is. The key for the history is only in its file.
CREATE TABLE vendor_imports (
    tenant_id   text        NOT NULL REFERENCES tenants,
    vendor      text        NOT NULL,
    cursors     jsonb       NOT NULL DEFAULT '{}',
    last_run_at timestamptz,
    problem     text        CHECK (length(problem) BETWEEN 1 AND 300),
    events      bigint      NOT NULL DEFAULT 0,
    PRIMARY KEY (tenant_id, vendor)
);

DO $$
DECLARE one text;
BEGIN
    FOREACH one IN ARRAY ARRAY['vendor_people', 'vendor_sessions', 'vendor_requests', 'vendor_events',
            'vendor_connections', 'vendor_imports'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', one);
        EXECUTE format(
            'CREATE POLICY one_company ON %I USING (tenant_id = current_setting(''pharos.tenant_id'', true))', one);
    END LOOP;
END $$;

GRANT SELECT ON bundles TO pharos_vendor;
GRANT SELECT (tenant_id, kind, session_id, user_id, agent, lifted_at) ON stops TO pharos_vendor;
GRANT SELECT, UPDATE (sequence) ON vendor_people TO pharos_vendor;
GRANT SELECT, INSERT, UPDATE ON vendor_sessions, vendor_connections TO pharos_vendor;
GRANT SELECT, INSERT ON vendor_requests TO pharos_vendor;
GRANT INSERT (tenant_id, event) ON vendor_events TO pharos_vendor;

GRANT SELECT ON vendor_people, vendor_connections TO pharos_app;
GRANT SELECT, DELETE ON vendor_events TO pharos_app;
GRANT SELECT (tenant_id, received_at), DELETE ON vendor_requests TO pharos_app;
GRANT SELECT, INSERT, UPDATE ON vendor_imports TO pharos_app;

GRANT SELECT (tenant_id, user_id), DELETE ON vendor_people TO pharos_cleaner;
GRANT SELECT (tenant_id, user_id, updated_at), DELETE ON vendor_sessions TO pharos_cleaner;
GRANT SELECT (tenant_id, user_id, created_at), DELETE ON vendor_events TO pharos_cleaner;
GRANT SELECT (tenant_id, received_at), DELETE ON vendor_requests TO pharos_cleaner;

-- Find or make the person and the device behind an account at a vendor. It is the only way for
-- pharos_vendor to write a person, and it only ever touches people that it has made itself.
CREATE FUNCTION vendor_person(p_tenant text, p_vendor text, p_vendor_user_id text, p_email text,
        p_groups text[], p_new_user text, p_new_device text)
    RETURNS TABLE (user_id text, device_id text, groups text[])
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
#variable_conflict use_column
DECLARE
    v_email    text := COALESCE(left(p_email, 256), '');
    v_subject  text := 'vendor:' || p_vendor || ':' || p_vendor_user_id;
    v_known    public.vendor_people%ROWTYPE;
    v_people   text[];
    v_user     text;
    v_name     text;
BEGIN
    -- This runs as the owner, so the row rules do not count here.
    IF p_tenant IS DISTINCT FROM current_setting('pharos.tenant_id', true) THEN
        RAISE EXCEPTION 'this is another company' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF p_vendor !~ '^[a-z0-9_]{1,64}$' OR p_vendor_user_id IS NULL OR length(p_vendor_user_id) > 256
        OR p_new_user !~ '^usr_[0-7][0-9A-HJKMNP-TV-Z]{25}$'
        OR p_new_device !~ '^dev_[0-7][0-9A-HJKMNP-TV-Z]{25}$' THEN
        RAISE EXCEPTION 'this is not a person of a vendor' USING ERRCODE = 'invalid_parameter_value';
    END IF;
    -- Two first requests of one account must not make two people.
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant || '/' || v_subject, 24));
    SELECT * INTO v_known FROM public.vendor_people AS one
        WHERE one.tenant_id = p_tenant AND one.vendor = p_vendor AND one.vendor_user_id = p_vendor_user_id;

    IF p_vendor_user_id <> '' AND v_email <> '' THEN
        -- Only people from the login of the company. Two with one address are nobody.
        SELECT array_agg(person.user_id) INTO v_people FROM public.users AS person
            WHERE person.tenant_id = p_tenant AND lower(person.email) = lower(v_email) AND person.email <> ''
            AND person.subject !~ '^(vendor|gone):';
        IF cardinality(v_people) = 1 THEN
            v_user := v_people[1];
        END IF;
    ELSIF v_known.user_id IS NOT NULL THEN
        v_user := v_known.user_id; -- without an address nothing says that this changed
    END IF;

    IF v_user IS NULL THEN
        v_name := CASE WHEN p_vendor_user_id = '' THEN 'Unknown'
            ELSE COALESCE(NULLIF(v_email, ''), p_vendor_user_id) END;
        INSERT INTO public.users AS person (tenant_id, user_id, subject, name, email, groups)
            VALUES (p_tenant, p_new_user, v_subject, v_name, v_email, '{}')
            ON CONFLICT (tenant_id, subject) DO UPDATE SET name = excluded.name, email = excluded.email
            WHERE (person.name, person.email) IS DISTINCT FROM (excluded.name, excluded.email);
        SELECT person.user_id INTO v_user FROM public.users AS person
            WHERE person.tenant_id = p_tenant AND person.subject = v_subject;
    END IF;
    -- The groups of a person from the login come only from the login.
    IF p_groups IS NOT NULL THEN
        UPDATE public.users AS person SET groups = p_groups[1:1000]
            WHERE person.tenant_id = p_tenant AND person.user_id = v_user AND person.subject = v_subject
            AND person.groups IS DISTINCT FROM p_groups[1:1000];
    END IF;

    IF v_known.user_id IS DISTINCT FROM v_user THEN
        -- A device belongs to one person, so another person gets another one.
        IF v_known.device_id IS NOT NULL THEN
            UPDATE public.devices AS device SET revoked_at = now()
                WHERE device.tenant_id = p_tenant AND device.device_id = v_known.device_id;
        END IF;
        INSERT INTO public.devices (tenant_id, device_id, user_id, kind, last_seen_at)
            VALUES (p_tenant, p_new_device, v_user, 'vendor', now());
        INSERT INTO public.vendor_people AS one (tenant_id, vendor, vendor_user_id, user_id, device_id)
            VALUES (p_tenant, p_vendor, p_vendor_user_id, v_user, p_new_device)
            ON CONFLICT (tenant_id, vendor, vendor_user_id) DO UPDATE
            SET user_id = excluded.user_id, device_id = excluded.device_id, sequence = 0;
        v_known.device_id := p_new_device;
    ELSE
        -- The cleaner forgets who was not here for long. One hour is exact enough for that.
        UPDATE public.devices AS device SET last_seen_at = now()
            WHERE device.tenant_id = p_tenant AND device.device_id = v_known.device_id
            AND (device.last_seen_at IS NULL OR device.last_seen_at < now() - interval '1 hour');
    END IF;
    RETURN QUERY SELECT person.user_id, v_known.device_id, person.groups FROM public.users AS person
        WHERE person.tenant_id = p_tenant AND person.user_id = v_user;
END $$;
REVOKE ALL ON FUNCTION vendor_person FROM PUBLIC;
GRANT EXECUTE ON FUNCTION vendor_person TO pharos_vendor, pharos_app;

-- Which companies have something to move or to forget. It gives away nothing except the IDs.
CREATE FUNCTION tenants_with_vendor_work() RETURNS SETOF text
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        SELECT tenant_id FROM public.tenants AS company
        WHERE EXISTS (SELECT FROM public.vendor_events AS one WHERE one.tenant_id = company.tenant_id)
        OR EXISTS (SELECT FROM public.vendor_requests AS one WHERE one.tenant_id = company.tenant_id
            AND one.received_at <= now() - interval '15 minutes')
        ORDER BY tenant_id
    $$;
REVOKE ALL ON FUNCTION tenants_with_vendor_work FROM PUBLIC;
GRANT EXECUTE ON FUNCTION tenants_with_vendor_work TO pharos_app;
