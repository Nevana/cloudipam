-- 0029_cloudipam_names: the project is called cloudipam, without a hyphen.
--
-- New defaults for the audit export. A sink that is already set up keeps its
-- index and sourcetype, so its events stay in one place.
ALTER TABLE ipam.settings
    ALTER COLUMN elastic_index     SET DEFAULT 'cloudipam-audit',
    ALTER COLUMN splunk_sourcetype SET DEFAULT 'cloudipam:audit';

UPDATE ipam.settings SET elastic_index = DEFAULT
    WHERE elastic_url IS NULL AND elastic_index = 'cloud-ipam-audit';
UPDATE ipam.settings SET splunk_sourcetype = DEFAULT
    WHERE splunk_hec_url IS NULL AND splunk_sourcetype = 'cloud-ipam:audit';
