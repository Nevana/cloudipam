-- 0001_foundation: schema, shared domains/functions, admin catalogs, settings.

-- btree_gist lets EXCLUDE constraints combine scalar equality (parent_id WITH =)
-- with the inet_ops GiST operator class (cidr WITH &&).
CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE SCHEMA IF NOT EXISTS ipam;

-- ─── Domains ────────────────────────────────────────────────────────────────

CREATE DOMAIN ipam.slug AS text
    CHECK (VALUE ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$');

CREATE DOMAIN ipam.dns_name AS text
    CHECK (
        length(VALUE) BETWEEN 1 AND 253
        AND VALUE ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$'
    );

-- Labels: a flat JSON object whose values are all strings.
CREATE DOMAIN ipam.labels AS jsonb
    CHECK (
        jsonb_typeof(VALUE) = 'object'
        AND NOT jsonb_path_exists(VALUE, '$.* ? (@.type() != "string")')
    );

-- ─── Shared row maintenance ────────────────────────────────────────────────

-- Bumps revision and updated_at on every UPDATE. The API exposes revision as
-- the ETag and checks it against If-Match.
CREATE FUNCTION ipam.touch_row() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.revision   := OLD.revision + 1;
    NEW.updated_at := now();
    RETURN NEW;
END
$$;

-- ─── Admin catalogs ────────────────────────────────────────────────────────
-- Catalog rows are keyed by slug. Child tables reference the slug with
-- ON UPDATE CASCADE so admins can rename entries, and ON DELETE RESTRICT so an
-- entry in use cannot be deleted (the API maps this to 409 IN_USE).

CREATE TABLE ipam.hyperscalers (
    slug                    ipam.slug   PRIMARY KEY,
    display_name            text        NOT NULL CHECK (length(display_name) BETWEEN 1 AND 128),
    description             text        NOT NULL DEFAULT '' CHECK (length(description) <= 2048),
    reserved_ips_per_subnet integer     NOT NULL DEFAULT 0 CHECK (reserved_ips_per_subnet BETWEEN 0 AND 256),
    enabled                 boolean     NOT NULL DEFAULT true,
    revision                bigint      NOT NULL DEFAULT 1,
    created_at              timestamptz NOT NULL DEFAULT now(),
    updated_at              timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ipam.stage_types (
    slug         ipam.slug   PRIMARY KEY,
    display_name text        NOT NULL CHECK (length(display_name) BETWEEN 1 AND 128),
    description  text        NOT NULL DEFAULT '' CHECK (length(description) <= 2048),
    sort_order   integer     NOT NULL DEFAULT 100 CHECK (sort_order BETWEEN 0 AND 10000),
    is_default   boolean     NOT NULL DEFAULT false,
    revision     bigint      NOT NULL DEFAULT 1,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ipam.subnet_types (
    slug         ipam.slug   PRIMARY KEY,
    display_name text        NOT NULL CHECK (length(display_name) BETWEEN 1 AND 128),
    description  text        NOT NULL DEFAULT '' CHECK (length(description) <= 2048),
    sort_order   integer     NOT NULL DEFAULT 100 CHECK (sort_order BETWEEN 0 AND 10000),
    is_default   boolean     NOT NULL DEFAULT false,
    revision     bigint      NOT NULL DEFAULT 1,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

-- Singleton row: typed columns with CHECKs rather than an untyped key/value bag.
CREATE TABLE ipam.settings (
    id                              boolean      PRIMARY KEY DEFAULT true CHECK (id),
    utilization_warning_threshold   numeric(4,3) NOT NULL DEFAULT 0.800,
    utilization_critical_threshold  numeric(4,3) NOT NULL DEFAULT 0.950,
    alert_eval_interval_seconds     integer      NOT NULL DEFAULT 60 CHECK (alert_eval_interval_seconds BETWEEN 10 AND 3600),
    alertmanager_url                text         CHECK (alertmanager_url IS NULL OR alertmanager_url ~ '^https?://'),
    revision                        bigint       NOT NULL DEFAULT 1,
    created_at                      timestamptz  NOT NULL DEFAULT now(),
    updated_at                      timestamptz  NOT NULL DEFAULT now(),
    CONSTRAINT settings_thresholds_ordered CHECK (
        utilization_warning_threshold > 0
        AND utilization_warning_threshold < utilization_critical_threshold
        AND utilization_critical_threshold <= 1
    )
);

CREATE TRIGGER hyperscalers_touch BEFORE UPDATE ON ipam.hyperscalers FOR EACH ROW EXECUTE FUNCTION ipam.touch_row();
CREATE TRIGGER stage_types_touch  BEFORE UPDATE ON ipam.stage_types  FOR EACH ROW EXECUTE FUNCTION ipam.touch_row();
CREATE TRIGGER subnet_types_touch BEFORE UPDATE ON ipam.subnet_types FOR EACH ROW EXECUTE FUNCTION ipam.touch_row();
CREATE TRIGGER settings_touch     BEFORE UPDATE ON ipam.settings     FOR EACH ROW EXECUTE FUNCTION ipam.touch_row();

-- ─── Seed data ─────────────────────────────────────────────────────────────

INSERT INTO ipam.hyperscalers (slug, display_name, reserved_ips_per_subnet, description) VALUES
    ('aws',     'Amazon Web Services', 5, 'Network, VPC router, DNS, future use and broadcast'),
    ('azure',   'Microsoft Azure',     5, 'Network, gateway, 2x Azure DNS and broadcast'),
    ('gcp',     'Google Cloud',        4, 'Network, gateway, second-to-last and broadcast'),
    ('stackit', 'STACKIT',             3, 'Assumed network, gateway and broadcast; check against STACKIT docs'),
    ('onprem',  'On-Prem',             2, 'Network and broadcast')
ON CONFLICT (slug) DO NOTHING;

INSERT INTO ipam.stage_types (slug, display_name, sort_order, is_default) VALUES
    ('dev',    'Development', 10, true),
    ('test',   'Test',        20, true),
    ('int',    'Integration', 30, true),
    ('prod',   'Production',  40, true),
    ('shared', 'Shared',      50, true)
ON CONFLICT (slug) DO NOTHING;

INSERT INTO ipam.subnet_types (slug, display_name, sort_order, is_default) VALUES
    ('inbound',  'Inbound',  10, true),
    ('outbound', 'Outbound', 20, true),
    ('internal', 'Internal', 30, true)
ON CONFLICT (slug) DO NOTHING;

INSERT INTO ipam.settings (id) VALUES (true) ON CONFLICT (id) DO NOTHING;
