-- What the dashboard shows besides sessions.

-- The newest known level of each connector on each device. It is null after the
-- connector was removed, so that a late event cannot bring it back.
CREATE TABLE connectors (
    tenant_id        text        NOT NULL,
    device_id        text        NOT NULL,
    connector        text        NOT NULL,
    protection_level text        CHECK (protection_level IN ('protected', 'partly_protected', 'monitor_only')),
    changed_at       timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, device_id, connector),
    FOREIGN KEY (tenant_id, device_id) REFERENCES devices
);

-- What the policies say to people, as pharos-decision read it. The newest words
-- of a policy stay when it is not in the newest bundle any more.
CREATE TABLE policy_words (
    tenant_id text NOT NULL REFERENCES tenants,
    policy_id text NOT NULL,
    title     text NOT NULL,
    what      text,
    why       text,
    next      text,
    PRIMARY KEY (tenant_id, policy_id)
);

ALTER TABLE connectors ENABLE ROW LEVEL SECURITY;
ALTER TABLE policy_words ENABLE ROW LEVEL SECURITY;
CREATE POLICY one_company ON connectors USING (tenant_id = current_setting('pharos.tenant_id', true));
CREATE POLICY one_company ON policy_words USING (tenant_id = current_setting('pharos.tenant_id', true));

GRANT SELECT ON policy_words TO pharos_app;
GRANT SELECT, INSERT ON connectors TO pharos_app;
GRANT UPDATE (protection_level, changed_at) ON connectors TO pharos_app;
