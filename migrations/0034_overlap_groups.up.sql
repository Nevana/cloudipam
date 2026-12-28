-- 0034_overlap_groups: one alert per range that several orgs use.

-- Overlaps inside these ranges raise no alert.
ALTER TABLE ipam.settings
    ADD COLUMN accepted_overlap_ranges text[] NOT NULL DEFAULT '{}'
        CONSTRAINT settings_accepted_overlap_ranges CHECK (cardinality(accepted_overlap_ranges) <= 100);

-- An email target can get one mail for everything new instead of one per event.
ALTER TABLE ipam.webhook_targets
    ADD COLUMN digest boolean NOT NULL DEFAULT false
        CONSTRAINT webhook_targets_digest_check CHECK (NOT digest OR kind = 'email');
