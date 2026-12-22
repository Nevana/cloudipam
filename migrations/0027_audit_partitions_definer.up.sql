-- 0027_audit_partitions_definer: audit retention creates and drops monthly
-- partitions at runtime, which needs the owner of ipam.audit_log. Run those
-- functions with the owner's rights, so the application role can stay without
-- DDL rights when a separate role runs the migrations (migrate.databaseSecret).
-- Every name in them is schema-qualified, so the fixed search_path is safe.
ALTER FUNCTION ipam.audit_create_partition(date) SECURITY DEFINER SET search_path = pg_catalog, pg_temp;
ALTER FUNCTION ipam.audit_ensure_partitions()    SECURITY DEFINER SET search_path = pg_catalog, pg_temp;
ALTER FUNCTION ipam.purge_audit()                SECURITY DEFINER SET search_path = pg_catalog, pg_temp;
-- Only the owner and roles it grants EXECUTE to may call them.
REVOKE EXECUTE ON FUNCTION ipam.audit_create_partition(date), ipam.audit_ensure_partitions(), ipam.purge_audit() FROM PUBLIC;
