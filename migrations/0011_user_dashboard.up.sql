-- 0011_user_dashboard: each user's own dashboard layout (panels, sizes, order).
-- No row means the default layout. The layout is a UI preference, so it is
-- not audited; the API checks its shape, the database only that it is an array.
CREATE TABLE ipam.user_dashboards (
    user_id    uuid        PRIMARY KEY REFERENCES ipam.users (id) ON DELETE CASCADE,
    layout     jsonb       NOT NULL CONSTRAINT user_dashboards_array CHECK (jsonb_typeof(layout) = 'array'),
    updated_at timestamptz NOT NULL DEFAULT now()
);
