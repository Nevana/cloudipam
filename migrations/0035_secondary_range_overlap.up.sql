-- 0035_secondary_range_overlap: secondary ranges against the other networks of
-- their block.
--
-- 0003 compares a secondary range only with its own subnetwork. The clouds
-- refuse one that overlaps any other range of the same network, but reusing a
-- pod range in separate networks of one block is common too. So the setting
-- secondary_range_overlap decides: 'warn' allows the overlap and raises the
-- alert IpamSecondaryRangeOverlap, 'reject' refuses it here. Overlaps that
-- exist when it is switched to 'reject' stay, and stay visible as alerts.
ALTER TABLE ipam.settings
    ADD COLUMN secondary_range_overlap text NOT NULL DEFAULT 'warn'
        CONSTRAINT settings_secondary_range_overlap CHECK (secondary_range_overlap IN ('warn', 'reject'));

-- Runs for the changed subnetwork or secondary range. The block row is locked
-- first, so two writes under different stages cannot miss each other.
CREATE FUNCTION ipam.enforce_no_secondary_overlap() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    secondary boolean := TG_TABLE_NAME = 'secondary_ranges';
    net       uuid    := CASE WHEN TG_TABLE_NAME = 'secondary_ranges' THEN (to_jsonb(NEW) ->> 'subnetwork_id')::uuid ELSE NEW.id END;
    blk       uuid;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.cidr = OLD.cidr
       AND (to_jsonb(NEW) ->> TG_ARGV[0]) = (to_jsonb(OLD) ->> TG_ARGV[0]) THEN
        RETURN NULL;
    END IF;
    IF (SELECT secondary_range_overlap FROM ipam.settings WHERE id) IS DISTINCT FROM 'reject' THEN
        RETURN NULL;
    END IF;

    SELECT b.id INTO blk
    FROM ipam.subnetworks n JOIN ipam.stages s ON s.id = n.stage_id JOIN ipam.ip_blocks b ON b.id = s.block_id
    WHERE n.id = net FOR NO KEY UPDATE OF b;

    IF EXISTS (
        SELECT 1 FROM ipam.secondary_ranges x
        JOIN ipam.subnetworks n ON n.id = x.subnetwork_id JOIN ipam.stages s ON s.id = n.stage_id
        WHERE x.cidr && NEW.cidr AND x.subnetwork_id <> net AND s.block_id = blk)
    OR (secondary AND EXISTS (
        SELECT 1 FROM ipam.stages s JOIN ipam.subnetworks n ON n.stage_id = s.id
        WHERE s.block_id = blk AND s.cidr && NEW.cidr AND n.cidr && NEW.cidr AND n.id <> net))
    THEN
        -- The writer may not be allowed to see the other network, so it is not named.
        RAISE EXCEPTION '% overlaps another network of the block', NEW.cidr
            USING ERRCODE    = 'IP003',
                  SCHEMA     = TG_TABLE_SCHEMA,
                  TABLE      = TG_TABLE_NAME,
                  COLUMN     = 'cidr',
                  CONSTRAINT = 'secondary_ranges_off_block';
    END IF;
    RETURN NULL;
END
$$;

CREATE CONSTRAINT TRIGGER secondary_ranges_off_block
    AFTER INSERT OR UPDATE OF cidr, subnetwork_id ON ipam.secondary_ranges
    DEFERRABLE INITIALLY IMMEDIATE FOR EACH ROW
    EXECUTE FUNCTION ipam.enforce_no_secondary_overlap('subnetwork_id');
CREATE CONSTRAINT TRIGGER subnetworks_off_block_secondaries
    AFTER INSERT OR UPDATE OF cidr, stage_id ON ipam.subnetworks
    DEFERRABLE INITIALLY IMMEDIATE FOR EACH ROW
    EXECUTE FUNCTION ipam.enforce_no_secondary_overlap('stage_id');

-- A silence of the new alert names the block and the range.
ALTER TABLE ipam.alert_silences ADD COLUMN cidr cidr;
ALTER TABLE ipam.alert_silences DROP CONSTRAINT alert_silences_alertname_check;
ALTER TABLE ipam.alert_silences ADD CONSTRAINT alert_silences_alertname_check CHECK (alertname IN
    ('IpamCapacityWarning', 'IpamCapacityCritical', 'IpamCapacityExhaustionSoon', 'IpamCrossOrgOverlap', 'IpamSecondaryRangeOverlap'));
ALTER TABLE ipam.alert_silences ADD CONSTRAINT alert_silences_cidr CHECK (CASE WHEN alertname = 'IpamSecondaryRangeOverlap'
    THEN block_id IS NOT NULL AND cidr IS NOT NULL ELSE cidr IS NULL END);
DROP INDEX ipam.alert_silences_uq;
CREATE UNIQUE INDEX alert_silences_uq ON ipam.alert_silences (alertname,
    least(coalesce(stage_id, block_id), coalesce(other_block_id, stage_id, block_id)),
    greatest(coalesce(stage_id, block_id), coalesce(other_block_id, stage_id, block_id)),
    coalesce(cidr, '0.0.0.0/0'));
