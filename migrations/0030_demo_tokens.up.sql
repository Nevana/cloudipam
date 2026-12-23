-- 0030_demo_tokens: which session created an API token. Visitors of a public
-- demo (IPAM_DEMO) share one account; each may see and revoke only the tokens
-- of their own session.
ALTER TABLE ipam.sessions ADD COLUMN created_by uuid REFERENCES ipam.sessions (id) ON DELETE SET NULL;
CREATE INDEX sessions_created_by_idx ON ipam.sessions (created_by) WHERE created_by IS NOT NULL;
