DROP TRIGGER stages_protected_delete ON ipam.stages;
DROP TRIGGER ip_blocks_protected_delete ON ipam.ip_blocks;
DROP TRIGGER orgs_protected_delete ON ipam.orgs;
DROP FUNCTION ipam.refuse_protected_delete();
ALTER TABLE ipam.stages    DROP COLUMN deletion_protection;
ALTER TABLE ipam.ip_blocks DROP COLUMN deletion_protection;
ALTER TABLE ipam.orgs      DROP COLUMN deletion_protection;
