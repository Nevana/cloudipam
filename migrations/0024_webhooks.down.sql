DELETE FROM ipam.audit_log WHERE op IN ('ALERT_FIRING', 'ALERT_RESOLVED') OR resource_kind = 'webhook';
ALTER TABLE ipam.audit_log DROP CONSTRAINT audit_log_op_check;
ALTER TABLE ipam.audit_log ADD CONSTRAINT audit_log_op_check CHECK (op IN (
    'INSERT', 'UPDATE', 'DELETE',
    'SIGN_IN', 'SIGN_IN_FAILED', 'SIGN_OUT', 'TOKEN_CREATED', 'TOKEN_REVOKED', 'MFA_ENABLED', 'MFA_RESET'));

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
    ELSE tbl END;

ALTER TABLE ipam.settings DROP COLUMN webhook_allow_private_targets;
DELETE FROM ipam.log_export_cursors WHERE sink LIKE 'webhook:%';
ALTER TABLE ipam.log_export_cursors DROP CONSTRAINT log_export_cursors_sink_check;
ALTER TABLE ipam.log_export_cursors ADD CONSTRAINT log_export_cursors_sink_check CHECK (sink IN ('elastic', 'splunk'));
DROP TABLE ipam.webhook_targets;
DROP FUNCTION ipam.webhook_targets_cursor();
