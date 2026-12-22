-- Restore the 0006 retention function.
CREATE OR REPLACE FUNCTION ipam.purge_audit() RETURNS bigint
LANGUAGE plpgsql AS $$
DECLARE
    days integer;
    n    bigint;
BEGIN
    SELECT audit_retention_days INTO days FROM ipam.settings WHERE id;
    IF days IS NULL OR days = 0 THEN
        RETURN 0;
    END IF;
    DELETE FROM ipam.audit_log WHERE occurred_at < now() - make_interval(days => days);
    GET DIAGNOSTICS n = ROW_COUNT;
    RETURN n;
END
$$;

DROP TABLE IF EXISTS ipam.log_export_cursors;
DROP INDEX IF EXISTS ipam.audit_log_txid_idx;
ALTER TABLE ipam.audit_log DROP COLUMN IF EXISTS txid;
ALTER TABLE ipam.settings
    DROP CONSTRAINT IF EXISTS settings_splunk_token,
    DROP COLUMN IF EXISTS log_export_interval_seconds,
    DROP COLUMN IF EXISTS log_export_batch_size,
    DROP COLUMN IF EXISTS splunk_token_env,
    DROP COLUMN IF EXISTS splunk_sourcetype,
    DROP COLUMN IF EXISTS splunk_index,
    DROP COLUMN IF EXISTS splunk_hec_url,
    DROP COLUMN IF EXISTS elastic_api_key_env,
    DROP COLUMN IF EXISTS elastic_index,
    DROP COLUMN IF EXISTS elastic_url;
