-- 0024_webhooks: notify Slack, Teams or a JSON endpoint of events.
--
-- A target holds only the names of the server variables that carry its URL and
-- signing secret (IPAM_WEBHOOK_*), like the log export. Each target follows
-- its own cursor through the audit log; the cursor is a row of
-- log_export_cursors named "webhook:<name>", so delivery reuses the exporter's
-- exactly-once-per-cursor logic and Admin shows its progress the same way.
CREATE TABLE ipam.webhook_targets (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text        NOT NULL UNIQUE CHECK (name ~ '^[a-z0-9][a-z0-9_-]{0,62}$'),
    kind       text        NOT NULL CHECK (kind IN ('slack', 'teams', 'json')),
    url_env    text        NOT NULL CHECK (url_env ~ '^IPAM_WEBHOOK_[A-Z0-9_]{1,115}$'),
    secret_env text        CHECK (secret_env IS NULL OR secret_env ~ '^IPAM_WEBHOOK_[A-Z0-9_]{1,115}$'),
    -- Empty means every event.
    events     text[]      NOT NULL DEFAULT '{}'
        CHECK (events <@ ARRAY['alert.firing', 'alert.resolved', 'overlap.detected', 'node.created', 'node.deleted']),
    enabled    boolean     NOT NULL DEFAULT true,
    revision   bigint      NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    -- Generic JSON is always signed.
    CONSTRAINT webhook_targets_signed CHECK (kind <> 'json' OR secret_env IS NOT NULL)
);
CREATE TRIGGER webhook_targets_touch BEFORE UPDATE ON ipam.webhook_targets
    FOR EACH ROW EXECUTE FUNCTION ipam.touch_row();
CREATE TRIGGER webhook_targets_audit AFTER INSERT OR UPDATE OR DELETE ON ipam.webhook_targets
    FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();

-- A new target starts at the end of the log (every transaction below the
-- oldest running one is committed), so it does not replay history; a deleted
-- target takes its cursor with it.
CREATE FUNCTION ipam.webhook_targets_cursor() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        INSERT INTO ipam.log_export_cursors (sink, last_txid, last_id)
        VALUES ('webhook:' || NEW.name, pg_snapshot_xmin(pg_current_snapshot()), 0);
    ELSE
        DELETE FROM ipam.log_export_cursors WHERE sink = 'webhook:' || OLD.name;
    END IF;
    RETURN NULL;
END
$$;
CREATE TRIGGER webhook_targets_cursor AFTER INSERT OR DELETE ON ipam.webhook_targets
    FOR EACH ROW EXECUTE FUNCTION ipam.webhook_targets_cursor();

-- Cursors of webhook targets sit next to those of the log sinks. A new target
-- starts at the end of the log, so it does not replay history.
ALTER TABLE ipam.log_export_cursors DROP CONSTRAINT log_export_cursors_sink_check;
ALTER TABLE ipam.log_export_cursors ADD CONSTRAINT log_export_cursors_sink_check
    CHECK (sink IN ('elastic', 'splunk') OR sink ~ '^webhook:[a-z0-9][a-z0-9_-]{0,62}$');

-- Webhooks refuse private, loopback and link-local addresses (SSRF) unless
-- this is on.
ALTER TABLE ipam.settings ADD COLUMN webhook_allow_private_targets boolean NOT NULL DEFAULT false;

-- Alert transitions are written to the audit log, so webhooks (and the log
-- export) see them in order and exactly once.
ALTER TABLE ipam.audit_log DROP CONSTRAINT audit_log_op_check;
ALTER TABLE ipam.audit_log ADD CONSTRAINT audit_log_op_check CHECK (op IN (
    'INSERT', 'UPDATE', 'DELETE',
    'SIGN_IN', 'SIGN_IN_FAILED', 'SIGN_OUT', 'TOKEN_CREATED', 'TOKEN_REVOKED', 'MFA_ENABLED', 'MFA_RESET',
    'ALERT_FIRING', 'ALERT_RESOLVED'));

CREATE OR REPLACE FUNCTION ipam.audit_kind(tbl text) RETURNS text
LANGUAGE sql IMMUTABLE
RETURN CASE tbl
    WHEN 'orgs'               THEN 'org'
    WHEN 'ip_blocks'          THEN 'block'
    WHEN 'stages'             THEN 'stage'
    WHEN 'subnetworks'        THEN 'subnetwork'
    WHEN 'secondary_ranges'   THEN 'secondary_range'
    WHEN 'iam_bindings'       THEN 'iam_binding'
    WHEN 'users'              THEN 'user'
    WHEN 'groups'             THEN 'group'
    WHEN 'group_members'      THEN 'group_member'
    WHEN 'group_mappings'     THEN 'group_mapping'
    WHEN 'identity_providers' THEN 'identity_provider'
    WHEN 'hyperscalers'       THEN 'hyperscaler'
    WHEN 'stage_types'        THEN 'stage_type'
    WHEN 'subnet_types'       THEN 'subnet_type'
    WHEN 'settings'           THEN 'settings'
    WHEN 'roles'              THEN 'role'
    WHEN 'webhook_targets'    THEN 'webhook'
    ELSE tbl END;
