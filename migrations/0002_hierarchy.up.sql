-- 0002_hierarchy: Org → IP Block → Stage → Subnetwork → Secondary range.
--
-- Each CIDR-bearing table enforces:
--   * canonical CIDRs: the `cidr` type itself rejects host bits ("10.0.0.1/16" errors);
--   * no sibling overlap: EXCLUDE USING gist (parent_id WITH =, cidr inet_ops WITH &&).
--     This is race-free, because two concurrent inserts cannot both commit.
-- Containment in the parent (stage ⊆ block, subnetwork ⊆ stage) is a
-- cross-table rule, so migration 0003 adds it as constraint triggers.
-- Secondary ranges are exempt and may use a completely different range.
--
-- Constraint names are part of the API contract: the repository layer maps
-- them to error codes (*_no_overlap → CIDR_OVERLAP, *_name_uq → DUPLICATE, …).

CREATE TYPE ipam.secondary_range_kind AS ENUM ('pods', 'services');

CREATE TABLE ipam.orgs (
    id           uuid           PRIMARY KEY DEFAULT gen_random_uuid(),
    name         ipam.dns_name  NOT NULL,
    display_name text           NOT NULL DEFAULT '' CHECK (length(display_name) <= 128),
    description  text           NOT NULL DEFAULT '' CHECK (length(description) <= 2048),
    hyperscaler  ipam.slug      NOT NULL,
    labels       ipam.labels    NOT NULL DEFAULT '{}',
    revision     bigint         NOT NULL DEFAULT 1,
    created_at   timestamptz    NOT NULL DEFAULT now(),
    updated_at   timestamptz    NOT NULL DEFAULT now(),
    CONSTRAINT orgs_name_uq UNIQUE (name),
    CONSTRAINT orgs_hyperscaler_fk FOREIGN KEY (hyperscaler)
        REFERENCES ipam.hyperscalers (slug) ON UPDATE CASCADE ON DELETE RESTRICT
);
CREATE INDEX orgs_hyperscaler_idx ON ipam.orgs (hyperscaler);

CREATE TABLE ipam.ip_blocks (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      uuid        NOT NULL,
    name        ipam.slug   NOT NULL,
    cidr        cidr        NOT NULL,
    description text        NOT NULL DEFAULT '' CHECK (length(description) <= 2048),
    labels      ipam.labels NOT NULL DEFAULT '{}',
    revision    bigint      NOT NULL DEFAULT 1,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ip_blocks_org_fk FOREIGN KEY (org_id)
        REFERENCES ipam.orgs (id) ON DELETE CASCADE,
    CONSTRAINT ip_blocks_name_uq UNIQUE (org_id, name),
    CONSTRAINT ip_blocks_no_overlap
        EXCLUDE USING gist (org_id WITH =, cidr inet_ops WITH &&)
);
-- Global prefix index for /v1/lookup and cross-org overlap detection.
CREATE INDEX ip_blocks_cidr_gist ON ipam.ip_blocks USING gist (cidr inet_ops);

CREATE TABLE ipam.stages (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    block_id    uuid        NOT NULL,
    stage_type  ipam.slug   NOT NULL,
    cidr        cidr        NOT NULL,
    description text        NOT NULL DEFAULT '' CHECK (length(description) <= 2048),
    labels      ipam.labels NOT NULL DEFAULT '{}',
    revision    bigint      NOT NULL DEFAULT 1,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT stages_block_fk FOREIGN KEY (block_id)
        REFERENCES ipam.ip_blocks (id) ON DELETE CASCADE,
    CONSTRAINT stages_stage_type_fk FOREIGN KEY (stage_type)
        REFERENCES ipam.stage_types (slug) ON UPDATE CASCADE ON DELETE RESTRICT,
    CONSTRAINT stages_name_uq UNIQUE (block_id, stage_type),
    CONSTRAINT stages_no_overlap
        EXCLUDE USING gist (block_id WITH =, cidr inet_ops WITH &&)
);
CREATE INDEX stages_stage_type_idx ON ipam.stages (stage_type);
CREATE INDEX stages_cidr_gist ON ipam.stages USING gist (cidr inet_ops);

CREATE TABLE ipam.subnetworks (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    stage_id    uuid        NOT NULL,
    name        ipam.slug   NOT NULL,
    subnet_type ipam.slug   NOT NULL,
    cidr        cidr        NOT NULL,
    region      text        CHECK (region IS NULL OR length(region) BETWEEN 1 AND 64),
    cloud_ref   text        CHECK (cloud_ref IS NULL OR length(cloud_ref) BETWEEN 1 AND 512),
    description text        NOT NULL DEFAULT '' CHECK (length(description) <= 2048),
    labels      ipam.labels NOT NULL DEFAULT '{}',
    revision    bigint      NOT NULL DEFAULT 1,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT subnetworks_stage_fk FOREIGN KEY (stage_id)
        REFERENCES ipam.stages (id) ON DELETE CASCADE,
    CONSTRAINT subnetworks_subnet_type_fk FOREIGN KEY (subnet_type)
        REFERENCES ipam.subnet_types (slug) ON UPDATE CASCADE ON DELETE RESTRICT,
    CONSTRAINT subnetworks_name_uq UNIQUE (stage_id, name),
    CONSTRAINT subnetworks_no_overlap
        EXCLUDE USING gist (stage_id WITH =, cidr inet_ops WITH &&)
);
CREATE INDEX subnetworks_subnet_type_idx ON ipam.subnetworks (subnet_type);
CREATE INDEX subnetworks_cidr_gist ON ipam.subnetworks USING gist (cidr inet_ops);

CREATE TABLE ipam.secondary_ranges (
    id            uuid                      PRIMARY KEY DEFAULT gen_random_uuid(),
    subnetwork_id uuid                      NOT NULL,
    name          ipam.slug                 NOT NULL,
    kind          ipam.secondary_range_kind NOT NULL,
    cidr          cidr                      NOT NULL,
    description   text                      NOT NULL DEFAULT '' CHECK (length(description) <= 2048),
    labels        ipam.labels               NOT NULL DEFAULT '{}',
    revision      bigint                    NOT NULL DEFAULT 1,
    created_at    timestamptz               NOT NULL DEFAULT now(),
    updated_at    timestamptz               NOT NULL DEFAULT now(),
    CONSTRAINT secondary_ranges_subnetwork_fk FOREIGN KEY (subnetwork_id)
        REFERENCES ipam.subnetworks (id) ON DELETE CASCADE,
    CONSTRAINT secondary_ranges_name_uq UNIQUE (subnetwork_id, name),
    -- Secondary ranges of one subnetwork never overlap, whatever their kind
    -- (pods vs services). They need not lie inside the subnetwork, but must
    -- not overlap its primary CIDR (trigger in 0003).
    CONSTRAINT secondary_ranges_no_overlap
        EXCLUDE USING gist (subnetwork_id WITH =, cidr inet_ops WITH &&)
);
CREATE INDEX secondary_ranges_cidr_gist ON ipam.secondary_ranges USING gist (cidr inet_ops);

CREATE TRIGGER orgs_touch             BEFORE UPDATE ON ipam.orgs             FOR EACH ROW EXECUTE FUNCTION ipam.touch_row();
CREATE TRIGGER ip_blocks_touch        BEFORE UPDATE ON ipam.ip_blocks        FOR EACH ROW EXECUTE FUNCTION ipam.touch_row();
CREATE TRIGGER stages_touch           BEFORE UPDATE ON ipam.stages           FOR EACH ROW EXECUTE FUNCTION ipam.touch_row();
CREATE TRIGGER subnetworks_touch      BEFORE UPDATE ON ipam.subnetworks      FOR EACH ROW EXECUTE FUNCTION ipam.touch_row();
CREATE TRIGGER secondary_ranges_touch BEFORE UPDATE ON ipam.secondary_ranges FOR EACH ROW EXECUTE FUNCTION ipam.touch_row();
