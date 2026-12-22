-- 0004_capacity_audit: capacity read models (API + Prometheus) and an audit trail.

-- Number of addresses in a prefix, exact for IPv6 (numeric, not bigint).
CREATE FUNCTION ipam.cidr_size(c cidr) RETURNS numeric
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
RETURN power(2::numeric, (CASE family(c) WHEN 4 THEN 32 ELSE 128 END) - masklen(c))::numeric(40, 0);

-- Per-node capacity. `allocated` sums the node's direct children, which is
-- exact because siblings cannot overlap.
CREATE VIEW ipam.block_capacity AS
SELECT b.id                                           AS block_id,
       b.org_id,
       ipam.cidr_size(b.cidr)                         AS total,
       coalesce(sum(ipam.cidr_size(s.cidr)), 0)       AS allocated,
       count(s.id)                                    AS child_count
FROM ipam.ip_blocks b
LEFT JOIN ipam.stages s ON s.block_id = b.id
GROUP BY b.id;

CREATE VIEW ipam.stage_capacity AS
SELECT s.id                                           AS stage_id,
       s.block_id,
       ipam.cidr_size(s.cidr)                         AS total,
       coalesce(sum(ipam.cidr_size(n.cidr)), 0)       AS allocated,
       count(n.id)                                    AS child_count
FROM ipam.stages s
LEFT JOIN ipam.subnetworks n ON n.stage_id = s.id
GROUP BY s.id;

-- Secondary ranges may lie outside the subnetwork, so they do not count as
-- allocated space here. The view only reports how many the subnetwork owns.
CREATE VIEW ipam.subnetwork_capacity AS
SELECT n.id                                           AS subnetwork_id,
       n.stage_id,
       ipam.cidr_size(n.cidr)                         AS total,
       greatest(ipam.cidr_size(n.cidr) - h.reserved_ips_per_subnet, 0) AS usable,
       count(r.id)                                    AS child_count
FROM ipam.subnetworks n
JOIN ipam.stages       s ON s.id   = n.stage_id
JOIN ipam.ip_blocks    b ON b.id   = s.block_id
JOIN ipam.orgs         o ON o.id   = b.org_id
JOIN ipam.hyperscalers h ON h.slug = o.hyperscaler
LEFT JOIN ipam.secondary_ranges r ON r.subnetwork_id = n.id
GROUP BY n.id, h.reserved_ips_per_subnet;

CREATE VIEW ipam.org_capacity AS
SELECT o.id                                           AS org_id,
       coalesce(sum(bc.total), 0)                     AS total,
       coalesce(sum(bc.allocated), 0)                 AS allocated,
       count(bc.block_id)                             AS child_count
FROM ipam.orgs o
LEFT JOIN ipam.block_capacity bc ON bc.org_id = o.id
GROUP BY o.id;

-- Blocks in different orgs that overlap. This is allowed, but raised as the
-- IpamCrossOrgOverlap alert. a.id < b.id reports each pair once.
CREATE VIEW ipam.cross_org_overlaps AS
SELECT a.id AS block_a, a.org_id AS org_a, a.cidr AS cidr_a,
       b.id AS block_b, b.org_id AS org_b, b.cidr AS cidr_b
FROM ipam.ip_blocks a
JOIN ipam.ip_blocks b ON a.cidr && b.cidr AND a.org_id <> b.org_id AND a.id < b.id;

-- ─── Audit ─────────────────────────────────────────────────────────────────
-- The service sets the actor and request id per transaction with
--   SELECT set_config('ipam.actor', $1, true), set_config('ipam.request_id', $2, true);

CREATE TABLE ipam.audit_log (
    id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    actor       text        NOT NULL,
    request_id  text,
    table_name  text        NOT NULL,
    op          text        NOT NULL CHECK (op IN ('INSERT', 'UPDATE', 'DELETE')),
    row_key     text        NOT NULL,
    old_row     jsonb,
    new_row     jsonb
);
CREATE INDEX audit_log_row_idx      ON ipam.audit_log (table_name, row_key, occurred_at DESC);
CREATE INDEX audit_log_occurred_idx ON ipam.audit_log USING brin (occurred_at);

CREATE FUNCTION ipam.audit_row() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    old_j jsonb := CASE WHEN TG_OP <> 'INSERT' THEN to_jsonb(OLD) END;
    new_j jsonb := CASE WHEN TG_OP <> 'DELETE' THEN to_jsonb(NEW) END;
    j     jsonb := coalesce(new_j, old_j);
BEGIN
    INSERT INTO ipam.audit_log (actor, request_id, table_name, op, row_key, old_row, new_row)
    VALUES (
        coalesce(nullif(current_setting('ipam.actor', true), ''), 'system'),
        nullif(current_setting('ipam.request_id', true), ''),
        TG_TABLE_NAME,
        TG_OP,
        coalesce(j ->> 'id', j ->> 'slug'),
        old_j,
        new_j
    );
    RETURN NULL;
END
$$;

CREATE TRIGGER hyperscalers_audit     AFTER INSERT OR UPDATE OR DELETE ON ipam.hyperscalers     FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
CREATE TRIGGER stage_types_audit      AFTER INSERT OR UPDATE OR DELETE ON ipam.stage_types      FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
CREATE TRIGGER subnet_types_audit     AFTER INSERT OR UPDATE OR DELETE ON ipam.subnet_types     FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
CREATE TRIGGER settings_audit         AFTER UPDATE                     ON ipam.settings         FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
CREATE TRIGGER orgs_audit             AFTER INSERT OR UPDATE OR DELETE ON ipam.orgs             FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
CREATE TRIGGER ip_blocks_audit        AFTER INSERT OR UPDATE OR DELETE ON ipam.ip_blocks        FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
CREATE TRIGGER stages_audit           AFTER INSERT OR UPDATE OR DELETE ON ipam.stages           FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
CREATE TRIGGER subnetworks_audit      AFTER INSERT OR UPDATE OR DELETE ON ipam.subnetworks      FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
CREATE TRIGGER secondary_ranges_audit AFTER INSERT OR UPDATE OR DELETE ON ipam.secondary_ranges FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();
