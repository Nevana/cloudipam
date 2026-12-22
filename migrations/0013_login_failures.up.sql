-- 0013_login_failures: failed local sign-ins, shared by every replica, so the
-- limiter counts attempts across all of them. The key is a hash of email and
-- client IP; rows older than an hour are purged by housekeeping.
CREATE TABLE ipam.login_failures (
    key       bytea       NOT NULL CONSTRAINT login_failures_key CHECK (length(key) = 32),
    failed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX login_failures_key_time ON ipam.login_failures (key, failed_at);
CREATE INDEX login_failures_time ON ipam.login_failures (failed_at);
