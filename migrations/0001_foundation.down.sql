DROP TABLE IF EXISTS ipam.settings;
DROP TABLE IF EXISTS ipam.subnet_types;
DROP TABLE IF EXISTS ipam.stage_types;
DROP TABLE IF EXISTS ipam.hyperscalers;
DROP FUNCTION IF EXISTS ipam.touch_row();
DROP DOMAIN IF EXISTS ipam.labels;
DROP DOMAIN IF EXISTS ipam.dns_name;
DROP DOMAIN IF EXISTS ipam.slug;
DROP SCHEMA IF EXISTS ipam;
-- btree_gist is left installed on purpose: other schemas may depend on it.
