-- 0009_stage_names: a block may hold several stages of the same type (two
-- prod stages, say). Stages get a name, unique within the block, which takes
-- over the role the stage type had in paths, the tree and imports; the type
-- stays a reference to the stage_types catalog. Existing stages are named
-- after their type.
ALTER TABLE ipam.stages ADD COLUMN name ipam.slug;

-- Filling in the names is not a change anyone made: skip the audit and
-- touch triggers (containment checks do not depend on the name either).
ALTER TABLE ipam.stages DISABLE TRIGGER USER;
UPDATE ipam.stages SET name = stage_type;
ALTER TABLE ipam.stages ENABLE TRIGGER USER;

ALTER TABLE ipam.stages ALTER COLUMN name SET NOT NULL;
ALTER TABLE ipam.stages DROP CONSTRAINT stages_name_uq;
ALTER TABLE ipam.stages ADD CONSTRAINT stages_name_uq UNIQUE (block_id, name);

-- Inserts without a name (older clients, hand-written SQL) name the stage
-- after its type, as before.
CREATE FUNCTION ipam.stage_default_name() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.name := coalesce(NEW.name, NEW.stage_type);
    RETURN NEW;
END
$$;
CREATE TRIGGER stages_default_name BEFORE INSERT ON ipam.stages
    FOR EACH ROW EXECUTE FUNCTION ipam.stage_default_name();
