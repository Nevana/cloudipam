-- 0025_identity_provider_kinds: more provider kinds, at most one provider per kind.
--
-- Okta, Auth0, Keycloak and GitLab are OpenID Connect providers with their own
-- presets in the UI. GitLab defaults to gitlab.com; the others need an issuer.
DO $$
DECLARE dup text;
BEGIN
    SELECT string_agg(kind || ' (' || ids || ')', ', ') INTO dup FROM (
        SELECT kind, string_agg(id, ', ' ORDER BY id) AS ids
        FROM ipam.identity_providers GROUP BY kind HAVING count(*) > 1) d;
    IF dup IS NOT NULL THEN
        RAISE EXCEPTION 'only one identity provider per kind is allowed; delete the extra ones first: %', dup;
    END IF;
END $$;

ALTER TABLE ipam.identity_providers
    DROP CONSTRAINT identity_providers_kind_check,
    ADD CONSTRAINT identity_providers_kind_check
        CHECK (kind IN ('local', 'google', 'entra', 'okta', 'auth0', 'keycloak', 'gitlab', 'oidc')),
    DROP CONSTRAINT identity_providers_oidc_issuer,
    ADD CONSTRAINT identity_providers_oidc_issuer
        CHECK (kind NOT IN ('okta', 'auth0', 'keycloak', 'oidc') OR issuer IS NOT NULL),
    ADD CONSTRAINT identity_providers_kind_uq UNIQUE (kind);
