-- 0008_log_export: ship the audit log to Elastic and Splunk.
--
-- Each sink is off while its URL is NULL, like alertmanager_url. Tokens are
-- never stored: the *_env columns hold the name of the server environment
-- variable that does. The names must start with IPAM_LOG_EXPORT_, so a
-- settings change cannot send another variable (IPAM_DATABASE_URL, say) to
-- an arbitrary URL.
ALTER TABLE ipam.settings
    ADD COLUMN elastic_url                 text    CHECK (elastic_url IS NULL OR elastic_url ~ '^https?://'),
    ADD COLUMN elastic_index               text    NOT NULL DEFAULT 'cloud-ipam-audit'
        CHECK (elastic_index ~ '^[a-z0-9][a-z0-9._-]{0,254}$'),
    ADD COLUMN elastic_api_key_env         text    CHECK (elastic_api_key_env IS NULL OR elastic_api_key_env ~ '^IPAM_LOG_EXPORT_[A-Z0-9_]{1,111}$'),
    ADD COLUMN splunk_hec_url              text    CHECK (splunk_hec_url IS NULL OR splunk_hec_url ~ '^https?://'),
    ADD COLUMN splunk_index                text    CHECK (splunk_index IS NULL OR splunk_index ~ '^[a-z0-9][a-z0-9_-]{0,79}$'),
    ADD COLUMN splunk_sourcetype           text    NOT NULL DEFAULT 'cloud-ipam:audit'
        CHECK (splunk_sourcetype ~ '^[A-Za-z0-9_.:-]{1,128}$'),
    ADD COLUMN splunk_token_env            text    CHECK (splunk_token_env IS NULL OR splunk_token_env ~ '^IPAM_LOG_EXPORT_[A-Z0-9_]{1,111}$'),
    ADD COLUMN log_export_batch_size       integer NOT NULL DEFAULT 500 CHECK (log_export_batch_size BETWEEN 1 AND 5000),
    ADD COLUMN log_export_interval_seconds integer NOT NULL DEFAULT 10 CHECK (log_export_interval_seconds BETWEEN 1 AND 3600),
    -- HEC always authenticates; Elastic may run without security in development.
    ADD CONSTRAINT settings_splunk_token CHECK (splunk_hec_url IS NULL OR splunk_token_env IS NOT NULL);

-- The id of the transaction that wrote each event. Identity values are handed
-- out before commit, so a reader following ids alone could pass over an event
-- whose transaction commits late. The exporter reads in (txid, id) order and
-- only events of transactions older than every running one, which can no
-- longer change. Existing events all get the migration's transaction id.
ALTER TABLE ipam.audit_log ADD COLUMN txid xid8 NOT NULL DEFAULT pg_current_xact_id();
CREATE INDEX audit_log_txid_idx ON ipam.audit_log (txid, id);

-- One cursor per sink: the last exported event, and the state shown in Admin.
-- Not audited, since every export round writes it.
CREATE TABLE ipam.log_export_cursors (
    sink                 text        PRIMARY KEY CHECK (sink IN ('elastic', 'splunk')),
    last_txid            xid8        NOT NULL DEFAULT '0',
    last_id              bigint      NOT NULL DEFAULT 0,
    exported_total       bigint      NOT NULL DEFAULT 0,
    last_attempt_at      timestamptz,
    last_success_at      timestamptz,
    last_error           text,
    last_error_at        timestamptz,
    consecutive_failures integer     NOT NULL DEFAULT 0
);
INSERT INTO ipam.log_export_cursors (sink) VALUES ('elastic'), ('splunk');

-- Retention waits for every enabled sink: an event is deleted only once it is
-- past the retention period and every enabled sink has exported it. A
-- disabled sink holds nothing back.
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
    DELETE FROM ipam.audit_log a
     WHERE a.occurred_at < now() - make_interval(days => days)
       AND NOT EXISTS (
           SELECT 1
             FROM ipam.settings s
             JOIN ipam.log_export_cursors c
               ON (c.sink = 'elastic' AND s.elastic_url IS NOT NULL)
               OR (c.sink = 'splunk' AND s.splunk_hec_url IS NOT NULL)
            WHERE s.id AND (a.txid, a.id) > (c.last_txid, c.last_id));
    GET DIAGNOSTICS n = ROW_COUNT;
    RETURN n;
END
$$;
