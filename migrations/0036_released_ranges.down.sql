DELETE FROM ipam.trash WHERE kind = 'subnetwork';
ALTER TABLE ipam.trash DROP CONSTRAINT trash_kind_check;
ALTER TABLE ipam.trash ADD CONSTRAINT trash_kind_check CHECK (kind IN ('org', 'block', 'stage'));

-- The functions of 0020.
CREATE OR REPLACE FUNCTION ipam.trash_subtree(p_kind text, p_id uuid) RETURNS uuid
LANGUAGE plpgsql AS $$
DECLARE
    orgs    uuid[] := CASE WHEN p_kind = 'org' THEN ARRAY[p_id] ELSE '{}' END;
    blocks  uuid[] := CASE p_kind WHEN 'org'   THEN ARRAY(SELECT id FROM ipam.ip_blocks WHERE org_id = p_id)
                                  WHEN 'block' THEN ARRAY[p_id] ELSE '{}' END;
    stgs    uuid[] := CASE p_kind WHEN 'stage' THEN ARRAY[p_id]
                                  ELSE ARRAY(SELECT id FROM ipam.stages WHERE block_id = ANY(blocks)) END;
    subs    uuid[] := ARRAY(SELECT id FROM ipam.subnetworks WHERE stage_id = ANY(stgs));
    snap    jsonb;
    v_name  text;
    v_cidr  cidr;
    v_parent uuid;
    tid     uuid;
BEGIN
    IF p_kind = 'org' THEN
        SELECT name::text, NULL, NULL INTO v_name, v_cidr, v_parent FROM ipam.orgs WHERE id = p_id;
    ELSIF p_kind = 'block' THEN
        SELECT name::text, cidr, org_id INTO v_name, v_cidr, v_parent FROM ipam.ip_blocks WHERE id = p_id;
    ELSE
        SELECT name::text, cidr, block_id INTO v_name, v_cidr, v_parent FROM ipam.stages WHERE id = p_id;
    END IF;
    IF v_name IS NULL THEN
        RETURN NULL;
    END IF;
    snap := jsonb_build_object(
        'orgs',             coalesce((SELECT jsonb_agg(to_jsonb(t)) FROM ipam.orgs t WHERE t.id = ANY(orgs)), '[]'),
        'ip_blocks',        coalesce((SELECT jsonb_agg(to_jsonb(t)) FROM ipam.ip_blocks t WHERE t.id = ANY(blocks)), '[]'),
        'stages',           coalesce((SELECT jsonb_agg(to_jsonb(t)) FROM ipam.stages t WHERE t.id = ANY(stgs)), '[]'),
        'subnetworks',      coalesce((SELECT jsonb_agg(to_jsonb(t)) FROM ipam.subnetworks t WHERE t.id = ANY(subs)), '[]'),
        'secondary_ranges', coalesce((SELECT jsonb_agg(to_jsonb(t)) FROM ipam.secondary_ranges t WHERE t.subnetwork_id = ANY(subs)), '[]'),
        'iam_bindings',     coalesce((SELECT jsonb_agg(to_jsonb(t)) FROM ipam.iam_bindings t
                                      WHERE t.org_id = ANY(orgs) OR t.block_id = ANY(blocks)
                                         OR t.stage_id = ANY(stgs) OR t.subnetwork_id = ANY(subs)), '[]'));
    INSERT INTO ipam.trash (kind, node_id, parent_id, name, cidr, deleted_by, snapshot)
    VALUES (p_kind, p_id, v_parent, v_name, v_cidr,
            coalesce(nullif(current_setting('ipam.actor', true), ''), 'system'), snap)
    RETURNING id INTO tid;
    RETURN tid;
END
$$;

CREATE OR REPLACE FUNCTION ipam.restore_trash(p_id uuid) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
    snap jsonb;
BEGIN
    DELETE FROM ipam.trash WHERE id = p_id RETURNING snapshot INTO snap;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'trash entry not found' USING ERRCODE = 'P0002';
    END IF;
    INSERT INTO ipam.orgs             SELECT * FROM jsonb_populate_recordset(NULL::ipam.orgs,             snap -> 'orgs');
    INSERT INTO ipam.ip_blocks        SELECT * FROM jsonb_populate_recordset(NULL::ipam.ip_blocks,        snap -> 'ip_blocks');
    INSERT INTO ipam.stages           SELECT * FROM jsonb_populate_recordset(NULL::ipam.stages,           snap -> 'stages');
    INSERT INTO ipam.subnetworks      SELECT * FROM jsonb_populate_recordset(NULL::ipam.subnetworks,      snap -> 'subnetworks');
    INSERT INTO ipam.secondary_ranges SELECT * FROM jsonb_populate_recordset(NULL::ipam.secondary_ranges, snap -> 'secondary_ranges');
    INSERT INTO ipam.iam_bindings
    SELECT b.* FROM jsonb_populate_recordset(NULL::ipam.iam_bindings, snap -> 'iam_bindings') b
    WHERE EXISTS (SELECT 1 FROM ipam.roles r WHERE r.id = b.role)
      AND (b.user_id IS NULL OR EXISTS (SELECT 1 FROM ipam.users u WHERE u.id = b.user_id))
      AND (b.group_id IS NULL OR EXISTS (SELECT 1 FROM ipam.groups g WHERE g.id = b.group_id))
    ON CONFLICT DO NOTHING;
END
$$;

DROP TRIGGER subnetworks_released ON ipam.subnetworks;
DROP FUNCTION ipam.record_released_range();
DROP TABLE ipam.released_ranges;
ALTER TABLE ipam.settings DROP COLUMN reuse_delay_days;
