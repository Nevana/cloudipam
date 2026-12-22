GRANT EXECUTE ON FUNCTION ipam.audit_create_partition(date), ipam.audit_ensure_partitions(), ipam.purge_audit() TO PUBLIC;
ALTER FUNCTION ipam.audit_create_partition(date) SECURITY INVOKER RESET search_path;
ALTER FUNCTION ipam.audit_ensure_partitions()    SECURITY INVOKER RESET search_path;
ALTER FUNCTION ipam.purge_audit()                SECURITY INVOKER RESET search_path;
