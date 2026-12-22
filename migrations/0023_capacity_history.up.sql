-- 0023_capacity_history: a daily capacity history per block and stage, and a
-- linear forecast of when each one is full.
--
-- One row per node and day (UTC), written by the leader (record_capacity_history)
-- and rebuilt once from the audit log for the days it still holds
-- (backfill_capacity_history). IPv4 and IPv6 are separate series: family is
-- stored, and nothing adds the two. Not audited: the leader writes it hourly.
CREATE TABLE ipam.capacity_history (
    node_kind text          NOT NULL CHECK (node_kind IN ('block', 'stage')),
    node_id   uuid          NOT NULL,
    family    text          NOT NULL CHECK (family IN ('ipv4', 'ipv6')),
    day       date          NOT NULL,
    allocated numeric(40,0) NOT NULL,
    total     numeric(40,0) NOT NULL,
    PRIMARY KEY (node_id, day)
);

-- Alert IpamCapacityExhaustionSoon fires when a forecast exhausts within this
-- many days; 0 turns it off.
ALTER TABLE ipam.settings
    ADD COLUMN capacity_exhaustion_alert_days integer NOT NULL DEFAULT 30
        CONSTRAINT settings_capacity_exhaustion_alert_days CHECK (capacity_exhaustion_alert_days BETWEEN 0 AND 3650);

-- Writes today's row for every block and stage (the last write of the day
-- wins), then applies retention: rows older than audit_retention_days
-- (0 = keep), and the rows of nodes that are gone, once the trash could no
-- longer restore them.
CREATE FUNCTION ipam.record_capacity_history() RETURNS void
LANGUAGE plpgsql AS $$
DECLARE
    today date := (now() AT TIME ZONE 'UTC')::date;
    keep  integer;
    trash integer;
BEGIN
    INSERT INTO ipam.capacity_history (node_kind, node_id, family, day, allocated, total)
    SELECT 'block', b.id, CASE family(b.cidr) WHEN 4 THEN 'ipv4' ELSE 'ipv6' END, today, c.allocated, c.total
      FROM ipam.block_capacity c JOIN ipam.ip_blocks b ON b.id = c.block_id
    UNION ALL
    SELECT 'stage', s.id, CASE family(s.cidr) WHEN 4 THEN 'ipv4' ELSE 'ipv6' END, today, c.allocated, c.total
      FROM ipam.stage_capacity c JOIN ipam.stages s ON s.id = c.stage_id
    ON CONFLICT (node_id, day) DO UPDATE SET allocated = EXCLUDED.allocated, total = EXCLUDED.total;

    SELECT audit_retention_days, trash_retention_days INTO keep, trash FROM ipam.settings WHERE id;
    IF keep > 0 THEN
        DELETE FROM ipam.capacity_history WHERE day < today - keep;
    END IF;
    DELETE FROM ipam.capacity_history h
     WHERE NOT EXISTS (SELECT 1 FROM ipam.ip_blocks b WHERE b.id = h.node_id)
       AND NOT EXISTS (SELECT 1 FROM ipam.stages s WHERE s.id = h.node_id)
       AND h.node_id IN (SELECT node_id FROM ipam.capacity_history GROUP BY node_id HAVING max(day) < today - trash - 1);
END
$$;

-- Rebuilds the days before today from the audit log: a node's allocation at
-- the end of a day is its allocation now minus every child change after that
-- day. Days start at the node's creation or the oldest audit event, whichever
-- is later. Rows that exist are kept. Returns the rows written.
CREATE FUNCTION ipam.backfill_capacity_history() RETURNS bigint
LANGUAGE plpgsql AS $$
DECLARE
    today     date := (now() AT TIME ZONE 'UTC')::date;
    first_day date;
    n         bigint;
BEGIN
    SELECT (min(occurred_at) AT TIME ZONE 'UTC')::date INTO first_day FROM ipam.audit_log;
    IF first_day IS NULL THEN
        RETURN 0;
    END IF;
    WITH deltas AS (
        SELECT (v.r ->> 'block_id')::uuid AS node_id, (a.occurred_at AT TIME ZONE 'UTC')::date AS day,
               sum(v.sign * ipam.cidr_size((v.r ->> 'cidr')::cidr)) AS delta
          FROM ipam.audit_log a CROSS JOIN LATERAL (VALUES (a.new_row, 1), (a.old_row, -1)) v(r, sign)
         WHERE a.table_name = 'stages' AND v.r IS NOT NULL
         GROUP BY 1, 2
        UNION ALL
        SELECT (v.r ->> 'stage_id')::uuid, (a.occurred_at AT TIME ZONE 'UTC')::date,
               sum(v.sign * ipam.cidr_size((v.r ->> 'cidr')::cidr))
          FROM ipam.audit_log a CROSS JOIN LATERAL (VALUES (a.new_row, 1), (a.old_row, -1)) v(r, sign)
         WHERE a.table_name = 'subnetworks' AND v.r IS NOT NULL
         GROUP BY 1, 2
    ), nodes AS (
        SELECT 'block' AS kind, b.id, CASE family(b.cidr) WHEN 4 THEN 'ipv4' ELSE 'ipv6' END AS family,
               greatest((b.created_at AT TIME ZONE 'UTC')::date, first_day) AS start, c.allocated, c.total
          FROM ipam.block_capacity c JOIN ipam.ip_blocks b ON b.id = c.block_id
        UNION ALL
        SELECT 'stage', s.id, CASE family(s.cidr) WHEN 4 THEN 'ipv4' ELSE 'ipv6' END,
               greatest((s.created_at AT TIME ZONE 'UTC')::date, first_day), c.allocated, c.total
          FROM ipam.stage_capacity c JOIN ipam.stages s ON s.id = c.stage_id
    ), series AS (
        SELECT n.kind, n.id, n.family, n.allocated, n.total, d::date AS day,
               n.allocated - coalesce(sum(x.delta) OVER (PARTITION BY n.id ORDER BY d DESC
                                      ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING), 0) AS at_end
          FROM nodes n
          CROSS JOIN LATERAL generate_series(n.start, today, interval '1 day') d
          LEFT JOIN deltas x ON x.node_id = n.id AND x.day = d::date
    )
    INSERT INTO ipam.capacity_history (node_kind, node_id, family, day, allocated, total)
    SELECT kind, id, family, day, greatest(at_end, 0), total FROM series WHERE day < today
    ON CONFLICT (node_id, day) DO NOTHING;
    GET DIAGNOSTICS n = ROW_COUNT;
    RETURN n;
END
$$;

-- Linear fit over the last 90 days, from nodes with at least 14 data points.
-- exhausts_at is the day the fitted line reaches the node's total (today when
-- it is full already), null when the trend is flat or falling or the day is
-- more than 100 years away. per_day is the slope in addresses per day.
CREATE VIEW ipam.capacity_forecast AS
WITH today AS (
    SELECT (now() AT TIME ZONE 'UTC')::date AS d
), fit AS (
    SELECT h.node_id, h.node_kind, h.family, count(*) AS based_on_days,
           regr_slope(h.allocated::float8, (h.day - date '2000-01-01')::float8)     AS per_day,
           regr_intercept(h.allocated::float8, (h.day - date '2000-01-01')::float8) AS intercept,
           (array_agg(h.total ORDER BY h.day DESC))[1]::float8                      AS total,
           (array_agg(h.allocated ORDER BY h.day DESC))[1]::float8                  AS allocated
      FROM ipam.capacity_history h, today
     WHERE h.day >= today.d - 90
     GROUP BY h.node_id, h.node_kind, h.family
    HAVING count(*) >= 14
)
SELECT f.node_id, f.node_kind, f.family, f.based_on_days::integer AS based_on_days, f.per_day,
       CASE
           WHEN f.allocated >= f.total THEN t.d
           WHEN f.per_day > 0 AND (f.total - f.intercept) / f.per_day - (t.d - date '2000-01-01') < 36500
               THEN greatest(t.d, date '2000-01-01' + ceil((f.total - f.intercept) / f.per_day)::integer)
       END AS exhausts_at
FROM fit f, today t;

SELECT ipam.backfill_capacity_history();
SELECT ipam.record_capacity_history();
