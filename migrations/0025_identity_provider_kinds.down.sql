-- The new kinds become generic OIDC, which they are; GitLab gets its default issuer.
-- Two of them may then share the kind oidc, so the per-kind rule goes first.
ALTER TABLE ipam.identity_providers
    DROP CONSTRAINT identity_providers_kind_uq,
    DROP CONSTRAINT identity_providers_oidc_issuer,
    DROP CONSTRAINT identity_providers_kind_check;

UPDATE ipam.identity_providers SET issuer = 'https://gitlab.com' WHERE kind = 'gitlab' AND issuer IS NULL;
UPDATE ipam.identity_providers SET kind = 'oidc' WHERE kind IN ('okta', 'auth0', 'keycloak', 'gitlab');

ALTER TABLE ipam.identity_providers
    ADD CONSTRAINT identity_providers_kind_check CHECK (kind IN ('local', 'google', 'entra', 'oidc')),
    ADD CONSTRAINT identity_providers_oidc_issuer CHECK (kind <> 'oidc' OR issuer IS NOT NULL);
