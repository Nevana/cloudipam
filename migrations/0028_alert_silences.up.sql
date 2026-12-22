-- 0026_alert_silences: users silence one alert on one node.
--
-- A silence is a lasting rule that can be turned off and on again. It covers
-- one alertname on one block or stage; an overlap silence covers one block's
-- overlap with one other block, or, with no other block, every cross-org
-- overlap of the block (callers who cannot see the other side silence that
-- way). The node is a block or a stage, so it is two columns with real
-- foreign keys: silences go away with their node.
CREATE TABLE ipam.alert_silences (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    alertname      text        NOT NULL CHECK (alertname IN
        ('IpamCapacityWarning', 'IpamCapacityCritical', 'IpamCapacityExhaustionSoon', 'IpamCrossOrgOverlap')),
    block_id       uuid        REFERENCES ipam.ip_blocks (id) ON DELETE CASCADE,
    stage_id       uuid        REFERENCES ipam.stages (id) ON DELETE CASCADE,
    other_block_id uuid        REFERENCES ipam.ip_blocks (id) ON DELETE CASCADE,
    reason         text        NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
    enabled        boolean     NOT NULL DEFAULT true,
    -- NULL: until turned off.
    expires_at     timestamptz,
    created_by     text        NOT NULL DEFAULT coalesce(nullif(current_setting('ipam.actor', true), ''), 'system'),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_by     text        NOT NULL DEFAULT coalesce(nullif(current_setting('ipam.actor', true), ''), 'system'),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    revision       bigint      NOT NULL DEFAULT 1,
    CONSTRAINT alert_silences_one_node CHECK (num_nonnulls(block_id, stage_id) = 1),
    -- Overlaps are between blocks; only they name another block.
    CONSTRAINT alert_silences_overlap CHECK (CASE WHEN alertname = 'IpamCrossOrgOverlap'
        THEN block_id IS NOT NULL AND other_block_id IS DISTINCT FROM block_id
        ELSE other_block_id IS NULL END),
    CONSTRAINT alert_silences_expiry CHECK (expires_at > created_at)
);
-- One silence per alert: (a, b) and (b, a) are the same overlap.
CREATE UNIQUE INDEX alert_silences_uq ON ipam.alert_silences (alertname,
    least(coalesce(stage_id, block_id), coalesce(other_block_id, stage_id, block_id)),
    greatest(coalesce(stage_id, block_id), coalesce(other_block_id, stage_id, block_id)));
CREATE INDEX alert_silences_stage_idx ON ipam.alert_silences (stage_id) WHERE stage_id IS NOT NULL;
CREATE INDEX alert_silences_other_idx ON ipam.alert_silences (other_block_id) WHERE other_block_id IS NOT NULL;

CREATE TRIGGER alert_silences_touch BEFORE UPDATE ON ipam.alert_silences
    FOR EACH ROW EXECUTE FUNCTION ipam.touch_row();
CREATE TRIGGER alert_silences_audit AFTER INSERT OR UPDATE OR DELETE ON ipam.alert_silences
    FOR EACH ROW EXECUTE FUNCTION ipam.audit_row();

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
    WHEN 'alert_silences'     THEN 'alert_silence'
    ELSE tbl END;

-- An alert that a silence starts or stops hiding is an event of its own, so
-- receivers can tell "accepted" from "fixed".
ALTER TABLE ipam.audit_log DROP CONSTRAINT audit_log_op_check;
ALTER TABLE ipam.audit_log ADD CONSTRAINT audit_log_op_check CHECK (op IN (
    'INSERT', 'UPDATE', 'DELETE',
    'SIGN_IN', 'SIGN_IN_FAILED', 'SIGN_OUT', 'TOKEN_CREATED', 'TOKEN_REVOKED', 'MFA_ENABLED', 'MFA_RESET',
    'ALERT_FIRING', 'ALERT_RESOLVED', 'ALERT_SILENCED', 'ALERT_UNSILENCED'));

ALTER TABLE ipam.webhook_targets DROP CONSTRAINT webhook_targets_events_check;
ALTER TABLE ipam.webhook_targets ADD CONSTRAINT webhook_targets_events_check CHECK (events <@ ARRAY[
    'alert.firing', 'alert.resolved', 'alert.silenced', 'alert.unsilenced',
    'overlap.detected', 'node.created', 'node.deleted']);

-- ipam.alerts.silence, granted on a block or stage, goes to the roles that
-- edit those nodes. Keep the list in step with domain.AllPermissions.
ALTER TABLE ipam.roles DROP CONSTRAINT roles_known_permissions;
ALTER TABLE ipam.roles ADD CONSTRAINT roles_known_permissions CHECK (
    cardinality(permissions) >= 1 AND permissions <@ ARRAY[
    'ipam.iam.getPolicy', 'ipam.iam.setPolicy', 'ipam.audit.list', 'ipam.alerts.silence',
    'ipam.orgs.get', 'ipam.orgs.create', 'ipam.orgs.update',
    'ipam.orgs.delete', 'ipam.blocks.get', 'ipam.blocks.create',
    'ipam.blocks.update', 'ipam.blocks.delete', 'ipam.stages.get',
    'ipam.stages.create', 'ipam.stages.update', 'ipam.stages.delete',
    'ipam.subnetworks.get', 'ipam.subnetworks.create', 'ipam.subnetworks.update',
    'ipam.subnetworks.delete', 'ipam.secondaryRanges.get', 'ipam.secondaryRanges.create',
    'ipam.secondaryRanges.update', 'ipam.secondaryRanges.delete']::text[]);
ALTER TABLE ipam.roles DISABLE TRIGGER roles_builtin_immutable;
UPDATE ipam.roles SET permissions = permissions || ARRAY['ipam.alerts.silence']
WHERE id IN ('roles/ipam.editor', 'roles/ipam.owner') AND NOT ('ipam.alerts.silence' = ANY (permissions));
ALTER TABLE ipam.roles ENABLE TRIGGER roles_builtin_immutable;
