DROP TRIGGER IF EXISTS stages_default_name ON ipam.stages;
DROP FUNCTION IF EXISTS ipam.stage_default_name();
-- Fails with a unique violation while a block holds two stages of one type.
ALTER TABLE ipam.stages DROP CONSTRAINT stages_name_uq;
ALTER TABLE ipam.stages ADD CONSTRAINT stages_name_uq UNIQUE (block_id, stage_type);
ALTER TABLE ipam.stages DROP COLUMN name;
