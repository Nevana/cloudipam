-- 0007_org_capacity_by_family: org totals per address family, so no figure
-- adds IPv4 and IPv6 together. ipam.org_capacity stays for one release
-- because older replicas still read it during a rolling deploy.
CREATE VIEW ipam.org_capacity_by_family AS
SELECT bc.org_id,
       family(b.cidr)      AS family,
       sum(bc.total)       AS total,
       sum(bc.allocated)   AS allocated,
       count(bc.block_id)  AS child_count
FROM ipam.block_capacity bc
JOIN ipam.ip_blocks b ON b.id = bc.block_id
GROUP BY bc.org_id, family(b.cidr);
