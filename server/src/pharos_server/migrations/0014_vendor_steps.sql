-- Copilot Studio. See docs/contracts.md section 14, "Copilot Studio".

-- Tools that were let through and whose answer has not come yet, as [hash of the tool, action ID].
ALTER TABLE vendor_sessions ADD COLUMN calls jsonb NOT NULL DEFAULT '[]';

-- Answers that came after the vendor had gone on. late is about the day, like the other numbers.
-- The store worker opens an incident for what is in late_total and not in late_told.
ALTER TABLE vendor_connections
    ADD COLUMN late integer NOT NULL DEFAULT 0,
    ADD COLUMN late_total bigint NOT NULL DEFAULT 0,
    ADD COLUMN late_told bigint NOT NULL DEFAULT 0,
    ADD COLUMN late_told_at timestamptz;
GRANT UPDATE (late_told, late_told_at) ON vendor_connections TO pharos_app;

-- "<tenant>/<object ID>" in the directory of Microsoft, from the company's own login (D-083).
ALTER TABLE users ADD COLUMN directory_id text NOT NULL DEFAULT ''
    CHECK (directory_id = '' OR directory_id ~ '^[0-9a-f-]{36}/[0-9a-f-]{36}$');
CREATE INDEX users_of_directory ON users (tenant_id, directory_id) WHERE directory_id <> '';
GRANT UPDATE (directory_id) ON users TO pharos_app, pharos_cleaner;

-- The same as in 0012_vendors.sql, and it also knows people by their directory.
DROP FUNCTION vendor_person(text, text, text, text, text[], text, text);
CREATE FUNCTION vendor_person(p_tenant text, p_vendor text, p_vendor_user_id text, p_email text,
        p_groups text[], p_new_user text, p_new_device text, p_directory text)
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

    IF p_vendor_user_id <> '' AND p_directory <> '' THEN
        -- The tenant and the object ID in the directory of Microsoft never change (D-083).
        SELECT array_agg(person.user_id) INTO v_people FROM public.users AS person
            WHERE person.tenant_id = p_tenant AND person.directory_id = p_directory
            AND person.subject !~ '^(vendor|gone):';
        IF cardinality(v_people) = 1 THEN
            v_user := v_people[1];
        END IF;
    ELSIF p_vendor_user_id <> '' AND v_email <> '' THEN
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
            ELSE COALESCE(NULLIF(v_email, ''), NULLIF(split_part(p_directory, '/', 2), ''), p_vendor_user_id) END;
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

CREATE OR REPLACE FUNCTION tenants_with_vendor_work() RETURNS SETOF text
    LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
    AS $$
        SELECT tenant_id FROM public.tenants AS company
        WHERE EXISTS (SELECT FROM public.vendor_events AS one WHERE one.tenant_id = company.tenant_id)
        OR EXISTS (SELECT FROM public.vendor_requests AS one WHERE one.tenant_id = company.tenant_id
            AND one.received_at <= now() - interval '15 minutes')
        OR EXISTS (SELECT FROM public.vendor_connections AS one WHERE one.tenant_id = company.tenant_id
            AND one.late_told < one.late_total
            AND (one.late_told_at IS NULL OR one.late_told_at < now() - interval '1 hour'))
        ORDER BY tenant_id
    $$;
