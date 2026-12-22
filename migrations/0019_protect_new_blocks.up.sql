-- 0019_protect_new_blocks: new blocks get deletion protection unless the
-- create request says otherwise.
ALTER TABLE ipam.settings ADD COLUMN protect_new_blocks boolean NOT NULL DEFAULT true;
