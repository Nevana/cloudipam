-- Custom roles lose the permission; one that held nothing else goes, with its bindings.
DELETE FROM ipam.iam_bindings WHERE role IN (SELECT id FROM ipam.roles WHERE NOT builtin AND permissions = ARRAY['ipam.alerts.silence']);
DELETE FROM ipam.roles WHERE NOT builtin AND permissions = ARRAY['ipam.alerts.silence'];
ALTER TABLE ipam.roles DISABLE TRIGGER roles_builtin_immutable;
UPDATE ipam.roles SET permissions = array_remove(permissions, 'ipam.alerts.silence') WHERE 'ipam.alerts.silence' = ANY (permissions);
ALTER TABLE ipam.roles ENABLE TRIGGER roles_builtin_immutable;
ALTER TABLE ipam.roles DROP CONSTRAINT roles_known_permissions;
ALTER TABLE ipam.roles ADD CONSTRAINT roles_known_permissions CHECK (
    cardinality(permissions) >= 1 AND permissions <@ ARRAY[
    'ipam.iam.getPolicy', 'ipam.iam.setPolicy', 'ipam.audit.list',
    'ipam.orgs.get', 'ipam.orgs.create', 'ipam.orgs.update',
    'ipam.orgs.delete', 'ipam.blocks.get', 'ipam.blocks.create',
    'ipam.blocks.update', 'ipam.blocks.delete', 'ipam.stages.get',
    'ipam.stages.create', 'ipam.stages.update', 'ipam.stages.delete',
    'ipam.subnetworks.get', 'ipam.subnetworks.create', 'ipam.subnetworks.update',
    'ipam.subnetworks.delete', 'ipam.secondaryRanges.get', 'ipam.secondaryRanges.create',
    'ipam.secondaryRanges.update', 'ipam.secondaryRanges.delete']::text[]);

UPDATE ipam.webhook_targets SET events = array_remove(array_remove(events, 'alert.silenced'), 'alert.unsilenced')
WHERE events && ARRAY['alert.silenced', 'alert.unsilenced'];
ALTER TABLE ipam.webhook_targets DROP CONSTRAINT webhook_targets_events_check;
ALTER TABLE ipam.webhook_targets ADD CONSTRAINT webhook_targets_events_check
    CHECK (events <@ ARRAY['alert.firing', 'alert.resolved', 'overlap.detected', 'node.created', 'node.deleted']);

DELETE FROM ipam.audit_log WHERE op IN ('ALERT_SILENCED', 'ALERT_UNSILENCED') OR resource_kind = 'alert_silence';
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

DROP TABLE ipam.alert_silences;
