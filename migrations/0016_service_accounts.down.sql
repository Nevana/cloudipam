-- Service accounts (and their tokens and bindings) are removed with the column.
DELETE FROM ipam.users WHERE is_service_account;
DROP TRIGGER group_members_no_service_accounts ON ipam.group_members;
DROP FUNCTION ipam.refuse_service_group_member();
ALTER TABLE ipam.users DROP CONSTRAINT users_service_shape;
ALTER TABLE ipam.users DROP COLUMN is_service_account;
