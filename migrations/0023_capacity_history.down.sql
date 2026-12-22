DROP VIEW ipam.capacity_forecast;
DROP FUNCTION ipam.backfill_capacity_history();
DROP FUNCTION ipam.record_capacity_history();
ALTER TABLE ipam.settings DROP COLUMN capacity_exhaustion_alert_days;
DROP TABLE ipam.capacity_history;
