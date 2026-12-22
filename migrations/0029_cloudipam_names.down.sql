ALTER TABLE ipam.settings
    ALTER COLUMN elastic_index     SET DEFAULT 'cloud-ipam-audit',
    ALTER COLUMN splunk_sourcetype SET DEFAULT 'cloud-ipam:audit';

UPDATE ipam.settings SET elastic_index = DEFAULT
    WHERE elastic_url IS NULL AND elastic_index = 'cloudipam-audit';
UPDATE ipam.settings SET splunk_sourcetype = DEFAULT
    WHERE splunk_hec_url IS NULL AND splunk_sourcetype = 'cloudipam:audit';
