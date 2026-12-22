-- 0014_log_export_skipped: events a sink refused for good and the exporter skipped.
ALTER TABLE ipam.log_export_cursors ADD COLUMN skipped_total bigint NOT NULL DEFAULT 0;
