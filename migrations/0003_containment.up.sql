-- 0003_containment: cross-table CIDR rules.
--
-- Containment covers stage ⊆ block and subnetwork ⊆ stage. Secondary ranges
-- are deliberately not covered: they may use a completely different range than
-- their subnetwork. They must, however, stay disjoint from their subnetwork's
-- primary CIDR, for every hyperscaler (see the bottom of this file).
--
-- Two directions are enforced, both as DEFERRABLE INITIALLY IMMEDIATE
-- constraint triggers. They behave like normal constraints, but a
-- restructuring transaction can run `SET CONSTRAINTS ALL DEFERRED` to grow a
-- parent and move its children in either order.
--
--   down: child.cidr <<= parent.cidr          on child INSERT / UPDATE OF cidr, parent FK
--   up:   all children <<= parent.cidr        on parent UPDATE OF cidr
--
-- Concurrency: the child-side check takes FOR SHARE on the parent row, and a
-- parent UPDATE holds FOR UPDATE on it. "Insert child" and "shrink parent"
-- therefore serialize, and READ COMMITTED re-reads the winner's row.
--
-- Custom SQLSTATEs, which the repository layer maps to API codes:
--   IP001  child not contained in parent    → 422 CIDR_NOT_CONTAINED
--   IP002  parent change would orphan child → 409 CIDR_WOULD_ORPHAN_CHILDREN
--   IP003  secondary range overlaps primary → 409 CIDR_OVERLAP

-- TG_ARGV[0] = parent table (schema-qualified), TG_ARGV[1] = FK column on the child.
CREATE FUNCTION ipam.enforce_within_parent() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    parent_tbl  text := TG_ARGV[0];
    fk_col      text := TG_ARGV[1];
    parent_id   uuid := (to_jsonb(NEW) ->> fk_col)::uuid;
    parent_cidr cidr;
BEGIN
    EXECUTE format('SELECT cidr FROM %s WHERE id = $1 FOR SHARE', parent_tbl)
        INTO parent_cidr USING parent_id;

    -- A missing parent is reported by the FK constraint instead.
    IF parent_cidr IS NULL THEN
        RETURN NULL;
    END IF;

    IF NOT (NEW.cidr <<= parent_cidr) THEN
        RAISE EXCEPTION '% % is not contained in parent %', TG_TABLE_NAME, NEW.cidr, parent_cidr
            USING ERRCODE    = 'IP001',
                  SCHEMA     = TG_TABLE_SCHEMA,
                  TABLE      = TG_TABLE_NAME,
                  COLUMN     = 'cidr',
                  CONSTRAINT = TG_TABLE_NAME || '_within_parent',
                  DETAIL     = json_build_object(
                                   'id', NEW.id, 'cidr', NEW.cidr,
                                   'parent_id', parent_id, 'parent_cidr', parent_cidr)::text;
    END IF;
    RETURN NULL;
END
$$;

-- TG_ARGV[0] = child table (schema-qualified), TG_ARGV[1] = FK column on the child.
CREATE FUNCTION ipam.enforce_children_within() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    child_tbl text := TG_ARGV[0];
    fk_col    text := TG_ARGV[1];
    child_id  uuid;
    child_cidr cidr;
BEGIN
    IF NEW.cidr = OLD.cidr THEN
        RETURN NULL;
    END IF;

    EXECUTE format(
        'SELECT id, cidr FROM %s WHERE %I = $1 AND NOT (cidr <<= $2) ORDER BY cidr LIMIT 1',
        child_tbl, fk_col)
        INTO child_id, child_cidr USING NEW.id, NEW.cidr;

    IF child_id IS NOT NULL THEN
        RAISE EXCEPTION 'changing % cidr % -> % would orphan child % (%)',
                        TG_TABLE_NAME, OLD.cidr, NEW.cidr, child_id, child_cidr
            USING ERRCODE    = 'IP002',
                  SCHEMA     = TG_TABLE_SCHEMA,
                  TABLE      = TG_TABLE_NAME,
                  COLUMN     = 'cidr',
                  CONSTRAINT = TG_TABLE_NAME || '_contains_children',
                  DETAIL     = json_build_object(
                                   'id', NEW.id, 'cidr', NEW.cidr,
                                   'child_table', child_tbl,
                                   'child_id', child_id, 'child_cidr', child_cidr)::text;
    END IF;
    RETURN NULL;
END
$$;

-- ─── Child → parent (down) ─────────────────────────────────────────────────

CREATE CONSTRAINT TRIGGER stages_within_parent
    AFTER INSERT OR UPDATE OF cidr, block_id ON ipam.stages
    DEFERRABLE INITIALLY IMMEDIATE FOR EACH ROW
    EXECUTE FUNCTION ipam.enforce_within_parent('ipam.ip_blocks', 'block_id');

CREATE CONSTRAINT TRIGGER subnetworks_within_parent
    AFTER INSERT OR UPDATE OF cidr, stage_id ON ipam.subnetworks
    DEFERRABLE INITIALLY IMMEDIATE FOR EACH ROW
    EXECUTE FUNCTION ipam.enforce_within_parent('ipam.stages', 'stage_id');

-- ─── Parent → children (up) ────────────────────────────────────────────────

CREATE CONSTRAINT TRIGGER ip_blocks_contains_children
    AFTER UPDATE OF cidr ON ipam.ip_blocks
    DEFERRABLE INITIALLY IMMEDIATE FOR EACH ROW
    EXECUTE FUNCTION ipam.enforce_children_within('ipam.stages', 'block_id');

CREATE CONSTRAINT TRIGGER stages_contains_children
    AFTER UPDATE OF cidr ON ipam.stages
    DEFERRABLE INITIALLY IMMEDIATE FOR EACH ROW
    EXECUTE FUNCTION ipam.enforce_children_within('ipam.subnetworks', 'stage_id');

-- ─── Secondary ranges ∩ subnetwork primary = ∅ ─────────────────────────────
-- Checked from both sides with the same locking scheme as above: the secondary
-- side takes FOR SHARE on the subnetwork row, and a subnetwork UPDATE holds
-- FOR UPDATE on it.

CREATE FUNCTION ipam.enforce_secondary_off_primary() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    primary_cidr cidr;
BEGIN
    SELECT cidr INTO primary_cidr
    FROM ipam.subnetworks WHERE id = NEW.subnetwork_id FOR SHARE;

    IF primary_cidr IS NOT NULL AND NEW.cidr && primary_cidr THEN
        RAISE EXCEPTION 'secondary range % overlaps primary cidr % of its subnetwork', NEW.cidr, primary_cidr
            USING ERRCODE    = 'IP003',
                  SCHEMA     = TG_TABLE_SCHEMA,
                  TABLE      = TG_TABLE_NAME,
                  COLUMN     = 'cidr',
                  CONSTRAINT = 'secondary_ranges_off_primary',
                  DETAIL     = json_build_object(
                                   'id', NEW.id, 'cidr', NEW.cidr,
                                   'subnetwork_id', NEW.subnetwork_id, 'primary_cidr', primary_cidr)::text;
    END IF;
    RETURN NULL;
END
$$;

CREATE FUNCTION ipam.enforce_primary_off_secondaries() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    range_id   uuid;
    range_cidr cidr;
BEGIN
    IF NEW.cidr = OLD.cidr THEN
        RETURN NULL;
    END IF;

    SELECT id, cidr INTO range_id, range_cidr
    FROM ipam.secondary_ranges
    WHERE subnetwork_id = NEW.id AND cidr && NEW.cidr
    ORDER BY cidr LIMIT 1;

    IF range_id IS NOT NULL THEN
        RAISE EXCEPTION 'subnetwork cidr % would overlap its secondary range % (%)', NEW.cidr, range_id, range_cidr
            USING ERRCODE    = 'IP003',
                  SCHEMA     = TG_TABLE_SCHEMA,
                  TABLE      = TG_TABLE_NAME,
                  COLUMN     = 'cidr',
                  CONSTRAINT = 'subnetworks_off_secondaries',
                  DETAIL     = json_build_object(
                                   'id', NEW.id, 'cidr', NEW.cidr,
                                   'secondary_range_id', range_id, 'secondary_range_cidr', range_cidr)::text;
    END IF;
    RETURN NULL;
END
$$;

CREATE CONSTRAINT TRIGGER secondary_ranges_off_primary
    AFTER INSERT OR UPDATE OF cidr, subnetwork_id ON ipam.secondary_ranges
    DEFERRABLE INITIALLY IMMEDIATE FOR EACH ROW
    EXECUTE FUNCTION ipam.enforce_secondary_off_primary();

CREATE CONSTRAINT TRIGGER subnetworks_off_secondaries
    AFTER UPDATE OF cidr ON ipam.subnetworks
    DEFERRABLE INITIALLY IMMEDIATE FOR EACH ROW
    EXECUTE FUNCTION ipam.enforce_primary_off_secondaries();
