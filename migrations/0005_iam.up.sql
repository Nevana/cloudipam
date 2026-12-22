-- 0005_iam: identity and access management, modelled on Google Cloud IAM.
--
--   * Identity providers: local accounts, Google, Microsoft Entra ID, generic OIDC.
--   * Users (local or federated) and groups (manual members or synced from IdP claims).
--   * Roles are named permission sets; bindings attach a role to a user or group on
--     a resource (root, org, block, stage, subnetwork). A binding applies to the
--     resource and everything below it.
--   * Super admins bypass IAM and manage the platform. At least one active super
--     admin must always exist (constraint trigger, SQLSTATE IP004).

-- ─── Identity providers ─────────────────────────────────────────────────────
CREATE TABLE ipam.identity_providers (
    id                ipam.slug   PRIMARY KEY,
    kind              text        NOT NULL CHECK (kind IN ('local', 'google', 'entra', 'oidc')),
    display_name      text        NOT NULL CHECK (length(display_name) BETWEEN 1 AND 128),
    issuer            text        CHECK (issuer IS NULL OR issuer ~ '^https?://'),
    client_id         text        CHECK (client_id IS NULL OR length(client_id) BETWEEN 1 AND 512),
    -- Name of the environment variable holding the client secret. Secrets
    -- never live in the database.
    client_secret_env text        CHECK (client_secret_env IS NULL OR client_secret_env ~ '^[A-Z_][A-Z0-9_]{0,127}$'),
    tenant_id         text        CHECK (tenant_id IS NULL OR length(tenant_id) BETWEEN 1 AND 128),
    allowed_domains   text[]      NOT NULL DEFAULT '{}',
    groups_claim      text        NOT NULL DEFAULT 'groups',
    auto_provision    boolean     NOT NULL DEFAULT true,
    enabled           boolean     NOT NULL DEFAULT true,
    revision          bigint      NOT NULL DEFAULT 1,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT identity_providers_federated_config CHECK (
        kind = 'local' OR (client_id IS NOT NULL AND client_secret_env IS NOT NULL)),
    CONSTRAINT identity_providers_entra_tenant CHECK (kind <> 'entra' OR tenant_id IS NOT NULL),
    CONSTRAINT identity_providers_oidc_issuer CHECK (kind <> 'oidc' OR issuer IS NOT NULL),
    CONSTRAINT identity_providers_single_local CHECK (kind <> 'local' OR id = 'local')
);

INSERT INTO ipam.identity_providers (id, kind, display_name)
VALUES ('local', 'local', 'Local accounts')
ON CONFLICT (id) DO NOTHING;

-- ─── Users ──────────────────────────────────────────────────────────────────
CREATE TABLE ipam.users (
    id               uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    provider         ipam.slug   NOT NULL,
    email            text        NOT NULL CHECK (email ~ '^[^@\s]+@[^@\s]+$' AND length(email) <= 320),
    display_name     text        NOT NULL DEFAULT '' CHECK (length(display_name) <= 128),
    -- OIDC subject (Google "sub", Entra "oid"). NULL until a pre-provisioned
    -- federated user signs in for the first time, and always NULL for local users.
    external_subject text,
    password_hash    text,
    is_super_admin   boolean     NOT NULL DEFAULT false,
    disabled         boolean     NOT NULL DEFAULT false,
    last_login_at    timestamptz,
    revision         bigint      NOT NULL DEFAULT 1,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT users_provider_fk FOREIGN KEY (provider)
        REFERENCES ipam.identity_providers (id) ON UPDATE CASCADE ON DELETE RESTRICT,
    CONSTRAINT users_subject_uq UNIQUE (provider, external_subject),
    CONSTRAINT users_local_shape CHECK (provider <> 'local' OR external_subject IS NULL),
    CONSTRAINT users_federated_no_password CHECK (provider = 'local' OR password_hash IS NULL)
);
CREATE UNIQUE INDEX users_email_uq ON ipam.users (provider, lower(email));

-- ─── Groups ─────────────────────────────────────────────────────────────────
CREATE TABLE ipam.groups (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    name         ipam.slug   NOT NULL,
    display_name text        NOT NULL DEFAULT '' CHECK (length(display_name) <= 128),
    description  text        NOT NULL DEFAULT '' CHECK (length(description) <= 2048),
    revision     bigint      NOT NULL DEFAULT 1,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT groups_name_uq UNIQUE (name)
);

-- source = 'manual' for memberships managed in IPAM, or the provider id for
-- memberships synced from that IdP's groups claim at sign-in.
CREATE TABLE ipam.group_members (
    group_id uuid      NOT NULL REFERENCES ipam.groups (id) ON DELETE CASCADE,
    user_id  uuid      NOT NULL REFERENCES ipam.users (id) ON DELETE CASCADE,
    source   text      NOT NULL DEFAULT 'manual',
    PRIMARY KEY (group_id, user_id, source)
);
CREATE INDEX group_members_user_idx ON ipam.group_members (user_id);

-- Maps an IdP group claim value (Google group email, Entra group object id)
-- to an IPAM group.
CREATE TABLE ipam.group_mappings (
    group_id       uuid      NOT NULL REFERENCES ipam.groups (id) ON DELETE CASCADE,
    provider       ipam.slug NOT NULL REFERENCES ipam.identity_providers (id) ON UPDATE CASCADE ON DELETE CASCADE,
    external_group text      NOT NULL CHECK (length(external_group) BETWEEN 1 AND 256),
    PRIMARY KEY (provider, external_group, group_id)
);

-- ─── Roles ──────────────────────────────────────────────────────────────────
CREATE TABLE ipam.roles (
    id          text        PRIMARY KEY CHECK (id ~ '^roles/[a-zA-Z0-9._-]{1,64}$'),
    title       text        NOT NULL,
    description text        NOT NULL DEFAULT '',
    permissions text[]      NOT NULL,
    builtin     boolean     NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now()
);

INSERT INTO ipam.roles (id, title, description, builtin, permissions) VALUES
('roles/ipam.viewer', 'IPAM Viewer', 'Read the resource, everything below it, and its access policy.', true, ARRAY[
    'ipam.orgs.get', 'ipam.blocks.get', 'ipam.stages.get', 'ipam.subnetworks.get', 'ipam.secondaryRanges.get',
    'ipam.iam.getPolicy']),
('roles/ipam.allocator', 'IPAM Allocator', 'Viewer, plus manage subnetworks and secondary ranges.', true, ARRAY[
    'ipam.orgs.get', 'ipam.blocks.get', 'ipam.stages.get', 'ipam.subnetworks.get', 'ipam.secondaryRanges.get',
    'ipam.iam.getPolicy',
    'ipam.subnetworks.create', 'ipam.subnetworks.update', 'ipam.subnetworks.delete',
    'ipam.secondaryRanges.create', 'ipam.secondaryRanges.update', 'ipam.secondaryRanges.delete']),
('roles/ipam.editor', 'IPAM Editor', 'Create, change and delete everything below the resource.', true, ARRAY[
    'ipam.orgs.get', 'ipam.blocks.get', 'ipam.stages.get', 'ipam.subnetworks.get', 'ipam.secondaryRanges.get',
    'ipam.iam.getPolicy',
    'ipam.orgs.create', 'ipam.orgs.update',
    'ipam.blocks.create', 'ipam.blocks.update', 'ipam.blocks.delete',
    'ipam.stages.create', 'ipam.stages.update', 'ipam.stages.delete',
    'ipam.subnetworks.create', 'ipam.subnetworks.update', 'ipam.subnetworks.delete',
    'ipam.secondaryRanges.create', 'ipam.secondaryRanges.update', 'ipam.secondaryRanges.delete']),
('roles/ipam.owner', 'IPAM Owner', 'Editor, plus delete orgs and manage access.', true, ARRAY[
    'ipam.orgs.get', 'ipam.blocks.get', 'ipam.stages.get', 'ipam.subnetworks.get', 'ipam.secondaryRanges.get',
    'ipam.iam.getPolicy', 'ipam.iam.setPolicy',
    'ipam.orgs.create', 'ipam.orgs.update', 'ipam.orgs.delete',
    'ipam.blocks.create', 'ipam.blocks.update', 'ipam.blocks.delete',
    'ipam.stages.create', 'ipam.stages.update', 'ipam.stages.delete',
    'ipam.subnetworks.create', 'ipam.subnetworks.update', 'ipam.subnetworks.delete',
    'ipam.secondaryRanges.create', 'ipam.secondaryRanges.update', 'ipam.secondaryRanges.delete'])
ON CONFLICT (id) DO NOTHING;

-- ─── Bindings ───────────────────────────────────────────────────────────────
-- The resource is the one non-NULL anchor column, or none for the root. Real
-- foreign keys mean a binding disappears with its resource.
CREATE TABLE ipam.iam_bindings (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        uuid        REFERENCES ipam.orgs (id) ON DELETE CASCADE,
    block_id      uuid        REFERENCES ipam.ip_blocks (id) ON DELETE CASCADE,
    stage_id      uuid        REFERENCES ipam.stages (id) ON DELETE CASCADE,
    subnetwork_id uuid        REFERENCES ipam.subnetworks (id) ON DELETE CASCADE,
    role          text        NOT NULL REFERENCES ipam.roles (id) ON DELETE RESTRICT,
    user_id       uuid        REFERENCES ipam.users (id) ON DELETE CASCADE,
    group_id      uuid        REFERENCES ipam.groups (id) ON DELETE CASCADE,
    created_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT iam_bindings_one_resource CHECK (num_nonnulls(org_id, block_id, stage_id, subnetwork_id) <= 1),
    CONSTRAINT iam_bindings_one_principal CHECK (num_nonnulls(user_id, group_id) = 1),
    CONSTRAINT iam_bindings_uq UNIQUE NULLS NOT DISTINCT (org_id, block_id, stage_id, subnetwork_id, role, user_id, group_id)
);
CREATE INDEX iam_bindings_user_idx  ON ipam.iam_bindings (user_id)  WHERE user_id  IS NOT NULL;
CREATE INDEX iam_bindings_group_idx ON ipam.iam_bindings (group_id) WHERE group_id IS NOT NULL;
CREATE INDEX iam_bindings_org_idx   ON ipam.iam_bindings (org_id)   WHERE org_id   IS NOT NULL;
CREATE INDEX iam_bindings_block_idx ON ipam.iam_bindings (block_id) WHERE block_id IS NOT NULL;
CREATE INDEX iam_bindings_stage_idx ON ipam.iam_bindings (stage_id) WHERE stage_id IS NOT NULL;
CREATE INDEX iam_bindings_subnet_idx ON ipam.iam_bindings (subnetwork_id) WHERE subnetwork_id IS NOT NULL;

-- Every node with the ids of its ancestors. Used to resolve inheritance.
CREATE VIEW ipam.node_paths AS
SELECT 'org'::text AS kind, o.id AS node_id, o.id AS org_id, NULL::uuid AS block_id, NULL::uuid AS stage_id, NULL::uuid AS subnetwork_id
FROM ipam.orgs o
UNION ALL
SELECT 'block', b.id, b.org_id, b.id, NULL, NULL FROM ipam.ip_blocks b
UNION ALL
SELECT 'stage', s.id, b.org_id, b.id, s.id, NULL
FROM ipam.stages s JOIN ipam.ip_blocks b ON b.id = s.block_id
UNION ALL
SELECT 'subnetwork', n.id, b.org_id, b.id, s.id, n.id
FROM ipam.subnetworks n JOIN ipam.stages s ON s.id = n.stage_id JOIN ipam.ip_blocks b ON b.id = s.block_id
UNION ALL
SELECT 'secondary_range', x.id, b.org_id, b.id, s.id, n.id
FROM ipam.secondary_ranges x JOIN ipam.subnetworks n ON n.id = x.subnetwork_id
JOIN ipam.stages s ON s.id = n.stage_id JOIN ipam.ip_blocks b ON b.id = s.block_id;

-- ─── Sessions and API tokens ────────────────────────────────────────────────
-- Only a SHA-256 of the token is stored; the token itself is shown once.
CREATE TABLE ipam.sessions (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    token_hash   bytea       NOT NULL UNIQUE,
    user_id      uuid        NOT NULL REFERENCES ipam.users (id) ON DELETE CASCADE,
    kind         text        NOT NULL CHECK (kind IN ('session', 'api_token')),
    name         text        CHECK (name IS NULL OR length(name) BETWEEN 1 AND 128),
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    last_used_at timestamptz,
    revoked_at   timestamptz
);
CREATE INDEX sessions_user_idx ON ipam.sessions (user_id, kind);

-- Pending OIDC authorization requests (state → nonce + PKCE verifier).
CREATE TABLE ipam.oidc_states (
    state         text        PRIMARY KEY,
    provider      ipam.slug   NOT NULL REFERENCES ipam.identity_providers (id) ON UPDATE CASCADE ON DELETE CASCADE,
    nonce         text        NOT NULL,
    code_verifier text        NOT NULL,
    redirect_to   text        NOT NULL DEFAULT '/',
    created_at    timestamptz NOT NULL DEFAULT now()
);

-- ─── Invariant: at least one active super admin ─────────────────────────────
-- Fires only when a row that *was* an active super admin changes or goes away.
-- The advisory lock serialises concurrent demotions, and each check re-reads
-- committed state, so two transactions cannot each remove "the other" admin.
CREATE FUNCTION ipam.enforce_super_admin_exists() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NOT (OLD.is_super_admin AND NOT OLD.disabled) THEN
        RETURN NULL;
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.is_super_admin AND NOT NEW.disabled THEN
        RETURN NULL;
    END IF;
    PERFORM pg_advisory_xact_lock(hashtext('ipam.super_admin'));
    IF NOT EXISTS (SELECT 1 FROM ipam.users WHERE is_super_admin AND NOT disabled) THEN
        RAISE EXCEPTION 'at least one active super admin must exist'
            USING ERRCODE = 'IP004', TABLE = 'users', CONSTRAINT = 'users_keep_super_admin';
    END IF;
    RETURN NULL;
END
$$;

CREATE CONSTRAINT TRIGGER users_keep_super_admin
    AFTER UPDATE OF is_super_admin, disabled OR DELETE ON ipam.users
    DEFERRABLE INITIALLY IMMEDIATE FOR EACH ROW
    EXECUTE FUNCTION ipam.enforce_super_admin_exists();

-- ─── Row maintenance and audit ──────────────────────────────────────────────
CREATE TRIGGER identity_providers_touch BEFORE UPDATE ON ipam.identity_providers FOR EACH ROW EXECUTE FUNCTION ipam.touch_row();
CREATE TRIGGER users_touch              BEFORE UPDATE ON ipam.users              FOR EACH ROW EXECUTE FUNCTION ipam.touch_row();
CREATE TRIGGER groups_touch             BEFORE UPDATE ON ipam.groups             FOR EACH ROW EXECUTE FUNCTION ipam.touch_row();

-- Audit without secrets: password hashes are never copied into the log.
CREATE OR REPLACE FUNCTION ipam.audit_row() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    old_j jsonb := CASE WHEN TG_OP <> 'INSERT' THEN to_jsonb(OLD) - 'password_hash' END;
    new_j jsonb := CASE WHEN TG_OP <> 'DELETE' THEN to_jsonb(NEW) - 'password_hash' END;
    j     jsonb := coalesce(new_j, old_j);
BEGIN
    INSERT INTO ipam.audit_log (actor, request_id, table_name, op, row_key, old_row, new_row)
    VALUES (
        coalesce(nullif(current_setting('ipam.actor', true), ''), 'system'),
        nullif(current_setting('ipam.request_id', true), ''),
        TG_TABLE_NAME,
        TG_OP,
        coalesce(j ->> 'id', j ->> 'slug', concat_ws('/', j ->> 'group_id', j ->> 'user_id')),
        old_j,
        new_j
    );
    RETURN NULL;
END
$$;

CREATE TRIGGER identity_providers_audit AFTER INSERT OR UPDATE OR DELETE ON ipam.identity_providers FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
CREATE TRIGGER users_audit              AFTER INSERT OR UPDATE OR DELETE ON ipam.users              FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
CREATE TRIGGER groups_audit             AFTER INSERT OR UPDATE OR DELETE ON ipam.groups             FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
CREATE TRIGGER group_members_audit      AFTER INSERT OR DELETE ON ipam.group_members                FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
CREATE TRIGGER group_mappings_audit     AFTER INSERT OR DELETE ON ipam.group_mappings               FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
CREATE TRIGGER iam_bindings_audit       AFTER INSERT OR DELETE ON ipam.iam_bindings                 FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
