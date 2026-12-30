-- The tables and the rights of pharos_vendor like in 0012_vendors.sql and
-- 0014_vendor_steps.sql of the server, which count. Here is only what the tests of this folder need. {schema} and {role} are replaced.

CREATE TABLE bundles (
    tenant_id text NOT NULL, bundle_version bigint NOT NULL, envelope text NOT NULL,
    PRIMARY KEY (tenant_id, bundle_version));
CREATE TABLE stops (
    tenant_id text NOT NULL, stop_id text NOT NULL, kind text NOT NULL, session_id text, user_id text, agent text,
    lifted_at timestamptz, PRIMARY KEY (tenant_id, stop_id));
CREATE TABLE vendor_people (
    tenant_id text NOT NULL, vendor text NOT NULL, vendor_user_id text NOT NULL, user_id text NOT NULL, device_id text NOT NULL,
    sequence bigint NOT NULL DEFAULT 0, groups text[] NOT NULL DEFAULT '{}', -- the real groups are in users
    PRIMARY KEY (tenant_id, vendor, vendor_user_id));
CREATE TABLE vendor_sessions (
    tenant_id text NOT NULL, session_id text NOT NULL, user_id text NOT NULL, vendor text NOT NULL, product text NOT NULL,
    labels text[] NOT NULL DEFAULT '{}', recent jsonb NOT NULL DEFAULT '[]', passed jsonb NOT NULL DEFAULT '[]', calls jsonb NOT NULL DEFAULT '[]',
    orders_at timestamptz, updated_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (tenant_id, session_id));
CREATE TABLE vendor_requests (
    tenant_id text NOT NULL, vendor text NOT NULL, request_id text NOT NULL, received_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, vendor, request_id));
CREATE TABLE vendor_events (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, tenant_id text NOT NULL, event jsonb NOT NULL CHECK (octet_length(event::text) <= 4194304),
    created_at timestamptz NOT NULL DEFAULT now(), user_id text GENERATED ALWAYS AS (event -> 'actor' ->> 'user_id') STORED);
CREATE TABLE vendor_connections (
    tenant_id text NOT NULL, vendor text NOT NULL, last_request_at timestamptz, last_verdict_ms real, day date,
    requests integer NOT NULL DEFAULT 0, denied integer NOT NULL DEFAULT 0, refused integer NOT NULL DEFAULT 0,
    unknown_types integer NOT NULL DEFAULT 0, tools_unknown jsonb NOT NULL DEFAULT '{}',
    late integer NOT NULL DEFAULT 0, late_total bigint NOT NULL DEFAULT 0, PRIMARY KEY (tenant_id, vendor));

DO $$
DECLARE one text;
BEGIN
    FOREACH one IN ARRAY ARRAY['bundles', 'stops', 'vendor_people', 'vendor_sessions', 'vendor_requests', 'vendor_events', 'vendor_connections'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', one);
        EXECUTE format('CREATE POLICY one_company ON %I USING (tenant_id = current_setting(''pharos.tenant_id'', true))', one);
    END LOOP;
END $$;

CREATE FUNCTION vendor_person(p_tenant text, p_vendor text, p_vendor_user_id text, p_email text, p_groups text[], p_new_user text, p_new_device text, p_directory text)
    RETURNS TABLE (user_id text, device_id text, groups text[])
    LANGUAGE plpgsql SECURITY DEFINER SET search_path = {schema}, pg_temp AS $$
    #variable_conflict use_column
    BEGIN
        IF p_tenant IS DISTINCT FROM current_setting('pharos.tenant_id', true) THEN
            RAISE EXCEPTION 'this is another company' USING ERRCODE = 'insufficient_privilege';
        END IF;
        RETURN QUERY INSERT INTO vendor_people AS p (tenant_id, vendor, vendor_user_id, user_id, device_id, groups)
        VALUES (p_tenant, p_vendor, p_vendor_user_id, p_new_user, p_new_device, coalesce(p_groups, '{}'))
        ON CONFLICT (tenant_id, vendor, vendor_user_id) DO UPDATE SET groups = coalesce(p_groups, p.groups)
        RETURNING p.user_id, p.device_id, p.groups;
    END $$;

GRANT USAGE ON SCHEMA {schema} TO {role};
GRANT SELECT ON bundles TO {role};
GRANT SELECT (tenant_id, kind, session_id, user_id, agent, lifted_at) ON stops TO {role};
GRANT SELECT, UPDATE (sequence) ON vendor_people TO {role};
GRANT SELECT, INSERT, UPDATE ON vendor_sessions, vendor_connections TO {role};
GRANT SELECT, INSERT ON vendor_requests TO {role};
GRANT INSERT (tenant_id, event) ON vendor_events TO {role};
REVOKE ALL ON FUNCTION vendor_person FROM PUBLIC;
GRANT EXECUTE ON FUNCTION vendor_person TO {role};
