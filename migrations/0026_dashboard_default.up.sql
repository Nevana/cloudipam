-- 0026_dashboard_default: the deployment's default dashboard layout, shown to
-- users who never saved their own. NULL is the UI's built-in layout.
ALTER TABLE ipam.settings ADD COLUMN dashboard_default_layout jsonb
    CHECK (dashboard_default_layout IS NULL
           OR (jsonb_typeof(dashboard_default_layout) = 'array' AND jsonb_array_length(dashboard_default_layout) BETWEEN 1 AND 32));
