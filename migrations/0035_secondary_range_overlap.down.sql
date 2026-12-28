DROP TRIGGER secondary_ranges_off_block ON ipam.secondary_ranges;
DROP TRIGGER subnetworks_off_block_secondaries ON ipam.subnetworks;
DROP FUNCTION ipam.enforce_no_secondary_overlap();
ALTER TABLE ipam.settings DROP COLUMN secondary_range_overlap;

DELETE FROM ipam.alert_silences WHERE alertname = 'IpamSecondaryRangeOverlap';
DROP INDEX ipam.alert_silences_uq;
ALTER TABLE ipam.alert_silences DROP CONSTRAINT alert_silences_cidr;
ALTER TABLE ipam.alert_silences DROP COLUMN cidr;
ALTER TABLE ipam.alert_silences DROP CONSTRAINT alert_silences_alertname_check;
ALTER TABLE ipam.alert_silences ADD CONSTRAINT alert_silences_alertname_check CHECK (alertname IN
    ('IpamCapacityWarning', 'IpamCapacityCritical', 'IpamCapacityExhaustionSoon', 'IpamCrossOrgOverlap'));
CREATE UNIQUE INDEX alert_silences_uq ON ipam.alert_silences (alertname,
    least(coalesce(stage_id, block_id), coalesce(other_block_id, stage_id, block_id)),
    greatest(coalesce(stage_id, block_id), coalesce(other_block_id, stage_id, block_id)));
