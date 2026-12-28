-- Accounts at a vendor whose person was deleted or forgotten here. The records of the vendor
-- still have them, so without this the history worker would bring the person back (T-122).
-- The hash names nobody by itself, but who knows the account can compute it. The worker never
-- reads back further than 90 days, so a row goes after that.
CREATE TABLE vendor_gone (
    tenant_id text        NOT NULL REFERENCES tenants,
    vendor    text        NOT NULL,
    account   text        NOT NULL CHECK (account ~ '^[0-9a-f]{64}$'),
    until     timestamptz NOT NULL, -- nothing up to this moment may come back
    PRIMARY KEY (tenant_id, vendor, account)
);
ALTER TABLE vendor_gone ENABLE ROW LEVEL SECURITY;
CREATE POLICY one_company ON vendor_gone USING (tenant_id = current_setting('pharos.tenant_id', true));
GRANT SELECT ON vendor_gone TO pharos_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON vendor_gone TO pharos_cleaner;
GRANT SELECT (vendor, vendor_user_id) ON vendor_people TO pharos_cleaner;

CREATE FUNCTION vendor_account(p_tenant text, p_vendor text, p_account text) RETURNS text
    LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, pg_temp
    AS $$ SELECT encode(sha256(convert_to(p_tenant || '/' || p_vendor || '/' || p_account, 'UTF8')), 'hex') $$;
REVOKE ALL ON FUNCTION vendor_account FROM PUBLIC;
GRANT EXECUTE ON FUNCTION vendor_account TO pharos_app, pharos_cleaner;
