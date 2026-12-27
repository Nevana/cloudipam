-- IAM schema invariant checks. Run against a freshly migrated, empty database:
--   psql "$DATABASE_URL" -qtA -f test/sql/iam_invariants.sql | grep -E '^(PASS|FAIL)'
\set ON_ERROR_STOP 0
SET search_path = ipam;

CREATE OR REPLACE FUNCTION pg_temp.expect(label text, stmt text, want text) RETURNS text LANGUAGE plpgsql AS $$
DECLARE got text := NULL; msg text := '';
BEGIN
  BEGIN EXECUTE stmt; EXCEPTION WHEN OTHERS THEN got := SQLSTATE; msg := SQLERRM; END;
  RETURN CASE WHEN got IS NOT DISTINCT FROM want THEN 'PASS ' ELSE 'FAIL ' END
      || rpad(label, 48) || coalesce(got, 'ok') || CASE WHEN msg <> '' THEN '  ' || left(msg, 80) ELSE '' END;
END $$;

INSERT INTO users (id, provider, email, password_hash, is_super_admin) VALUES
  ('00000000-0000-0000-0000-0000000000a1', 'local', 'root@local', 'x', true),
  ('00000000-0000-0000-0000-0000000000a2', 'local', 'alice@local', 'x', false);
INSERT INTO orgs (id, name, hyperscaler) VALUES ('00000000-0000-0000-0000-000000000001', 'eu.acme', 'aws');
INSERT INTO groups (id, name) VALUES ('00000000-0000-0000-0000-0000000000b1', 'netops');

SELECT pg_temp.expect('demote last super admin',          $q$UPDATE users SET is_super_admin = false WHERE email = 'root@local'$q$, 'IP004');
SELECT pg_temp.expect('disable last super admin',         $q$UPDATE users SET disabled = true WHERE email = 'root@local'$q$, 'IP004');
SELECT pg_temp.expect('delete last super admin',          $q$DELETE FROM users WHERE email = 'root@local'$q$, 'IP004');
SELECT pg_temp.expect('rename last super admin OK',       $q$UPDATE users SET display_name = 'Root' WHERE email = 'root@local'$q$, NULL);
SELECT pg_temp.expect('promote second admin',             $q$UPDATE users SET is_super_admin = true WHERE email = 'alice@local'$q$, NULL);
SELECT pg_temp.expect('now demoting first is OK',         $q$UPDATE users SET is_super_admin = false WHERE email = 'root@local'$q$, NULL);
SELECT pg_temp.expect('but not the remaining one',        $q$UPDATE users SET is_super_admin = false WHERE email = 'alice@local'$q$, 'IP004');
SELECT pg_temp.expect('swap in one statement OK',         $q$UPDATE users SET is_super_admin = NOT is_super_admin$q$, NULL);
SELECT pg_temp.expect('duplicate email per provider',     $q$INSERT INTO users (provider, email) VALUES ('local', 'ROOT@local')$q$, '23505');
SELECT pg_temp.expect('federated user with password',     $q$INSERT INTO identity_providers (id, kind, display_name, client_id, client_secret_env) VALUES ('google', 'google', 'Google', 'cid', 'GOOGLE_SECRET');
                                                             INSERT INTO users (provider, email, password_hash) VALUES ('google', 'x@acme.com', 'h')$q$, '23514');
SELECT pg_temp.expect('federated provider needs secret env', $q$INSERT INTO identity_providers (id, kind, display_name, client_id) VALUES ('g2', 'google', 'G', 'cid')$q$, '23514');
SELECT pg_temp.expect('entra needs tenant',               $q$INSERT INTO identity_providers (id, kind, display_name, client_id, client_secret_env) VALUES ('ms', 'entra', 'MS', 'cid', 'MS_SECRET')$q$, '23514');
SELECT pg_temp.expect('okta needs issuer',                $q$INSERT INTO identity_providers (id, kind, display_name, client_id, client_secret_env) VALUES ('okta', 'okta', 'Okta', 'cid', 'OKTA_SECRET')$q$, '23514');
SELECT pg_temp.expect('gitlab without issuer OK',         $q$INSERT INTO identity_providers (id, kind, display_name, client_id, client_secret_env) VALUES ('gitlab', 'gitlab', 'GitLab', 'cid', 'GITLAB_SECRET')$q$, NULL);
SELECT pg_temp.expect('second provider of a kind',        $q$INSERT INTO identity_providers (id, kind, display_name, client_id, client_secret_env) VALUES ('gitlab2', 'gitlab', 'GitLab 2', 'cid', 'GITLAB_SECRET')$q$, '23505');
SELECT pg_temp.expect('second local provider',            $q$INSERT INTO identity_providers (id, kind, display_name) VALUES ('local2', 'local', 'L')$q$, '23514');
SELECT pg_temp.expect('binding on org',                   $q$INSERT INTO iam_bindings (org_id, role, user_id) VALUES ('00000000-0000-0000-0000-000000000001', 'roles/ipam.viewer', '00000000-0000-0000-0000-0000000000a2')$q$, NULL);
SELECT pg_temp.expect('duplicate binding',                $q$INSERT INTO iam_bindings (org_id, role, user_id) VALUES ('00000000-0000-0000-0000-000000000001', 'roles/ipam.viewer', '00000000-0000-0000-0000-0000000000a2')$q$, '23505');
SELECT pg_temp.expect('root binding',                     $q$INSERT INTO iam_bindings (role, group_id) VALUES ('roles/ipam.viewer', '00000000-0000-0000-0000-0000000000b1')$q$, NULL);
SELECT pg_temp.expect('duplicate root binding (NULLs)',   $q$INSERT INTO iam_bindings (role, group_id) VALUES ('roles/ipam.viewer', '00000000-0000-0000-0000-0000000000b1')$q$, '23505');
SELECT pg_temp.expect('binding on two resources',         $q$INSERT INTO iam_bindings (org_id, block_id, role, user_id) VALUES ('00000000-0000-0000-0000-000000000001', gen_random_uuid(), 'roles/ipam.viewer', '00000000-0000-0000-0000-0000000000a2')$q$, '23514');
SELECT pg_temp.expect('binding with two principals',      $q$INSERT INTO iam_bindings (role, user_id, group_id) VALUES ('roles/ipam.viewer', '00000000-0000-0000-0000-0000000000a2', '00000000-0000-0000-0000-0000000000b1')$q$, '23514');
SELECT pg_temp.expect('unknown role',                     $q$INSERT INTO iam_bindings (role, user_id) VALUES ('roles/nope', '00000000-0000-0000-0000-0000000000a2')$q$, '23503');
SELECT pg_temp.expect('delete built-in role in use',       $q$DELETE FROM roles WHERE id = 'roles/ipam.viewer'$q$, 'IP007');
SELECT pg_temp.expect('deleting org drops its bindings',  $q$DELETE FROM orgs WHERE name = 'eu.acme'$q$, NULL);
SELECT CASE WHEN count(*) = 1 THEN 'PASS ' ELSE 'FAIL ' END || 'only the root binding is left (' || count(*) || ')' FROM iam_bindings;
SELECT CASE WHEN count(*) = 0 THEN 'PASS ' ELSE 'FAIL ' END || 'audit log never stores password hashes'
FROM audit_log WHERE table_name = 'users' AND (new_row ? 'password_hash' OR old_row ? 'password_hash');
SELECT pg_temp.expect('dashboard layout must be an array', $q$INSERT INTO user_dashboards (user_id, layout) VALUES ('00000000-0000-0000-0000-0000000000a2', '{}')$q$, '23514');
SELECT pg_temp.expect('dashboard layout array',            $q$INSERT INTO user_dashboards (user_id, layout) VALUES ('00000000-0000-0000-0000-0000000000a2', '[]')$q$, NULL);
SELECT pg_temp.expect('one layout per user',               $q$INSERT INTO user_dashboards (user_id, layout) VALUES ('00000000-0000-0000-0000-0000000000a2', '[]')$q$, '23505');

-- 0013: login failures are keyed by a SHA-256 hash.
SELECT pg_temp.expect('login failure key is a hash',       $q$INSERT INTO login_failures (key) VALUES ('\x00')$q$, '23514');
SELECT pg_temp.expect('login failure with a hash key',     $q$INSERT INTO login_failures (key) VALUES (sha256('a|b'))$q$, NULL);

-- 0016: service accounts have no password, are never super admin, join no group.
SELECT pg_temp.expect('service account with a password',   $q$INSERT INTO users (provider, email, password_hash, is_service_account) VALUES ('local', 'sa-a@service-account.invalid', 'h', true)$q$, '23514');
SELECT pg_temp.expect('service account as super admin',    $q$INSERT INTO users (provider, email, is_super_admin, is_service_account) VALUES ('local', 'sa-a@service-account.invalid', true, true)$q$, '23514');
SELECT pg_temp.expect('service account',                   $q$INSERT INTO users (id, provider, email, is_service_account) VALUES ('00000000-0000-0000-0000-0000000000a3', 'local', 'sa-a@service-account.invalid', true)$q$, NULL);
SELECT pg_temp.expect('service account in a group',        $q$INSERT INTO group_members (group_id, user_id) VALUES ('00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-0000000000a3')$q$, 'IP006');
SELECT pg_temp.expect('service account is promoted',       $q$UPDATE users SET is_super_admin = true WHERE id = '00000000-0000-0000-0000-0000000000a3'$q$, '23514');
SELECT pg_temp.expect('user in a group',                   $q$INSERT INTO group_members (group_id, user_id) VALUES ('00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-0000000000a2')$q$, NULL);
SELECT pg_temp.expect('binding for a service account',     $q$INSERT INTO iam_bindings (role, user_id) VALUES ('roles/ipam.viewer', '00000000-0000-0000-0000-0000000000a3')$q$, NULL);
SELECT pg_temp.expect('deleting it removes the binding',   $q$DELETE FROM users WHERE id = '00000000-0000-0000-0000-0000000000a3'$q$, NULL);
SELECT CASE WHEN count(*) = 0 THEN 'PASS ' ELSE 'FAIL ' END || rpad('  binding gone', 48) || count(*) FROM iam_bindings WHERE user_id = '00000000-0000-0000-0000-0000000000a3';

-- 0018: custom roles hold only known permissions; built-in roles never change.
SELECT pg_temp.expect('role with an unknown permission',   $q$INSERT INTO roles (id, title, permissions) VALUES ('roles/custom.typo', 'Typo', ARRAY['ipam.subnetworks.gett'])$q$, '23514');
SELECT pg_temp.expect('role without permissions',          $q$INSERT INTO roles (id, title, permissions) VALUES ('roles/custom.empty', 'Empty', ARRAY[]::text[])$q$, '23514');
SELECT pg_temp.expect('custom role outside roles/custom.', $q$INSERT INTO roles (id, title, permissions) VALUES ('roles/mine', 'Mine', ARRAY['ipam.orgs.get'])$q$, '23514');
SELECT pg_temp.expect('custom role',                       $q$INSERT INTO roles (id, title, permissions) VALUES ('roles/custom.reader', 'Reader', ARRAY['ipam.orgs.get'])$q$, NULL);
SELECT pg_temp.expect('change a custom role',              $q$UPDATE roles SET permissions = ARRAY['ipam.orgs.get', 'ipam.blocks.get'] WHERE id = 'roles/custom.reader'$q$, NULL);
SELECT pg_temp.expect('change to an unknown permission',   $q$UPDATE roles SET permissions = ARRAY['nope'] WHERE id = 'roles/custom.reader'$q$, '23514');
SELECT pg_temp.expect('change a built-in role',            $q$UPDATE roles SET permissions = ARRAY['ipam.orgs.get'] WHERE id = 'roles/ipam.viewer'$q$, 'IP007');
SELECT pg_temp.expect('delete a built-in role',            $q$DELETE FROM roles WHERE id = 'roles/ipam.owner'$q$, 'IP007');
SELECT pg_temp.expect('bind a custom role',                $q$INSERT INTO iam_bindings (role, user_id) VALUES ('roles/custom.reader', '00000000-0000-0000-0000-0000000000a2')$q$, NULL);
SELECT pg_temp.expect('delete a role that is in use',      $q$DELETE FROM roles WHERE id = 'roles/custom.reader'$q$, '23503');
SELECT pg_temp.expect('unused custom role can go',         $q$DELETE FROM iam_bindings WHERE role = 'roles/custom.reader'; DELETE FROM roles WHERE id = 'roles/custom.reader'$q$, NULL);

-- 0021: MFA data goes with the user; a recovery code is stored once per user.
INSERT INTO users (id, provider, email, display_name) VALUES ('00000000-0000-0000-0000-0000000000a9', 'local', 'mfa@x.test', 'mfa');
INSERT INTO user_mfa (user_id, secret_enc) VALUES ('00000000-0000-0000-0000-0000000000a9', '\x01');
INSERT INTO mfa_recovery_codes (user_id, code_hash) VALUES ('00000000-0000-0000-0000-0000000000a9', '\x02');
SELECT pg_temp.expect('one authenticator per user',        $q$INSERT INTO user_mfa (user_id, secret_enc) VALUES ('00000000-0000-0000-0000-0000000000a9', '\x03')$q$, '23505');
SELECT pg_temp.expect('one recovery code once',            $q$INSERT INTO mfa_recovery_codes (user_id, code_hash) VALUES ('00000000-0000-0000-0000-0000000000a9', '\x02')$q$, '23505');
SELECT pg_temp.expect('MFA audit operations are allowed',  $q$INSERT INTO audit_log (actor, table_name, op, row_key) VALUES ('a', 'auth', 'MFA_RESET', 'k')$q$, NULL);
SELECT pg_temp.expect('deleting the user removes its MFA', $q$DELETE FROM users WHERE id = '00000000-0000-0000-0000-0000000000a9'$q$, NULL);
SELECT CASE WHEN (SELECT count(*) FROM user_mfa) + (SELECT count(*) FROM mfa_recovery_codes) = 0 THEN 'PASS MFA rows cascade with the user' ELSE 'FAIL MFA rows cascade with the user' END;

-- 0031: reset links go with the user; an email target has recipients, every other kind a URL variable.
INSERT INTO users (id, provider, email, display_name) VALUES ('00000000-0000-0000-0000-0000000000aa', 'local', 'reset@x.test', 'reset');
INSERT INTO password_resets (token_hash, user_id, email, expires_at) VALUES ('\x01', '00000000-0000-0000-0000-0000000000aa', 'reset@x.test', now());
SELECT pg_temp.expect('deleting the user removes their link', $q$DELETE FROM users WHERE id = '00000000-0000-0000-0000-0000000000aa'$q$, NULL);
SELECT CASE WHEN (SELECT count(*) FROM password_resets) = 0 THEN 'PASS reset links cascade with the user' ELSE 'FAIL reset links cascade with the user' END;
SELECT pg_temp.expect('a reset is an audit operation',     $q$INSERT INTO audit_log (actor, table_name, op, row_key) VALUES ('a', 'auth', 'PASSWORD_RESET', 'k')$q$, NULL);
SELECT pg_temp.expect('email target with recipients',      $q$INSERT INTO webhook_targets (name, kind, url_env, recipients) VALUES ('m', 'email', '', '{a@x.test}')$q$, NULL);
SELECT pg_temp.expect('email target without recipients',   $q$INSERT INTO webhook_targets (name, kind, url_env) VALUES ('m2', 'email', '')$q$, '23514');
SELECT pg_temp.expect('email target with a URL variable',  $q$INSERT INTO webhook_targets (name, kind, url_env, recipients) VALUES ('m3', 'email', 'IPAM_WEBHOOK_X', '{a@x.test}')$q$, '23514');
SELECT pg_temp.expect('slack target without a URL',        $q$INSERT INTO webhook_targets (name, kind, url_env) VALUES ('s', 'slack', '')$q$, '23514');
SELECT pg_temp.expect('slack target with recipients',      $q$INSERT INTO webhook_targets (name, kind, url_env, recipients) VALUES ('s2', 'slack', 'IPAM_WEBHOOK_X', '{a@x.test}')$q$, '23514');

-- 0032: only a local user without a password can have an open invitation.
INSERT INTO users (id, provider, email, invite_expires_at) VALUES ('00000000-0000-0000-0000-0000000000ab', 'local', 'invited@x.test', now());
SELECT pg_temp.expect('a password ends the invitation',    $q$UPDATE users SET password_hash = 'x' WHERE id = '00000000-0000-0000-0000-0000000000ab'$q$, '23514');
SELECT pg_temp.expect('  both change together',            $q$UPDATE users SET password_hash = 'x', invite_expires_at = NULL WHERE id = '00000000-0000-0000-0000-0000000000ab'$q$, NULL);
SELECT pg_temp.expect('no invitation for federated users', $q$INSERT INTO users (provider, email, invite_expires_at) VALUES ('google', 'invited@x.test', now())$q$, '23514');
