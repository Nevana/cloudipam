DROP FUNCTION ipam.restore_trash(uuid);
DROP FUNCTION ipam.trash_subtree(text, uuid);
DROP TABLE ipam.trash;
ALTER TABLE ipam.settings DROP COLUMN trash_retention_days;
