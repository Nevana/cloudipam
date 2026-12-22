-- 0017_label_indexes: serve the label selectors of the list endpoints
-- (`labels @> '{"k":"v"}'` and `labels ?& array['k']`).
CREATE INDEX orgs_labels_gin             ON ipam.orgs             USING gin (labels);
CREATE INDEX ip_blocks_labels_gin        ON ipam.ip_blocks        USING gin (labels);
CREATE INDEX stages_labels_gin           ON ipam.stages           USING gin (labels);
CREATE INDEX subnetworks_labels_gin      ON ipam.subnetworks      USING gin (labels);
CREATE INDEX secondary_ranges_labels_gin ON ipam.secondary_ranges USING gin (labels);
