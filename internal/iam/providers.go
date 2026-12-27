package iam

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/Nevana/cloudipam/internal/auth"
	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

// ─── Identity providers ─────────────────────────────────────────────────────

func (s *Service) decorate(p *domain.IdentityProvider) *domain.IdentityProvider {
	p.Managed = s.managed.providers[p.ID]
	if p.Kind != "local" {
		p.SecretConfigured = auth.SecretConfigured(p)
		p.RedirectURI = s.oidc.RedirectURI(p.ID)
		if p.Issuer == nil {
			if iss := auth.Issuer(p); iss != "" {
				p.Issuer = &iss
			}
		}
	}
	return p
}

// PublicProviders lists the sign-in options for the login page.
func (s *Service) PublicProviders(ctx context.Context) ([]domain.PublicProvider, error) {
	ps, err := s.store.Read().ListProviders(ctx)
	if err != nil {
		return nil, err
	}
	out := []domain.PublicProvider{}
	for _, p := range ps {
		if !p.Enabled {
			continue
		}
		pp := domain.PublicProvider{ID: p.ID, Kind: p.Kind, DisplayName: p.DisplayName}
		if p.Kind != "local" {
			if p.ClientID == nil || !auth.SecretConfigured(p) {
				continue
			}
			pp.LoginURL = "/v1/auth/oidc/" + p.ID + "/login"
		} else {
			pp.PasswordReset = s.mailer != nil
		}
		out = append(out, pp)
	}
	if s.demoUser != "" {
		out = append(out, domain.PublicProvider{ID: "demo", Kind: "demo", DisplayName: "Demo"})
	}
	return out, nil
}

func (s *Service) ListProviders(ctx context.Context) ([]*domain.IdentityProvider, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	ps, err := s.store.Read().ListProviders(ctx)
	for _, p := range ps {
		s.decorate(p)
	}
	return ps, err
}

func (s *Service) GetProvider(ctx context.Context, id string) (*domain.IdentityProvider, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	p, err := s.store.Read().GetProvider(ctx, id, false)
	if err != nil {
		return nil, err
	}
	return s.decorate(p), nil
}

var (
	envNameRe = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,127}$`)
	domainRe  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)
	emailRe   = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
)

func validateProvider(p *domain.IdentityProvider) error {
	var f domain.FieldErrors
	f.Slug("id", p.ID)
	if !slices.Contains(domain.ProviderKinds, p.Kind) {
		f.Add("kind", domain.CodeValidation, "must be one of %s", strings.Join(domain.ProviderKinds[1:], ", "))
	}
	if f.Required("display_name", p.DisplayName) {
		f.MaxLen("display_name", p.DisplayName, 128)
	}
	if p.Kind != "local" {
		if p.ClientID == nil || *p.ClientID == "" {
			f.Add("client_id", domain.CodeValidation, "is required")
		}
		if p.ClientSecretEnv == nil || !envNameRe.MatchString(*p.ClientSecretEnv) {
			f.Add("client_secret_env", domain.CodeValidation, "must name an environment variable, e.g. IPAM_OIDC_GOOGLE_SECRET")
		}
	}
	if slices.Contains([]string{"okta", "auth0", "keycloak", "oidc"}, p.Kind) && (p.Issuer == nil || *p.Issuer == "") {
		f.Add("issuer", domain.CodeValidation, "is required for %s providers", p.Kind)
	}
	if p.Issuer != nil && *p.Issuer != "" && !auth.ValidIssuerURL(*p.Issuer) {
		f.Add("issuer", domain.CodeValidation, "must be an https URL (http only for localhost)")
	}
	if p.Kind == "entra" && (p.TenantID == nil || *p.TenantID == "") {
		f.Add("tenant_id", domain.CodeValidation, "is required for Entra ID (directory/tenant id); multi-tenant 'common' is not supported")
	}
	for i, d := range p.AllowedDomains {
		p.AllowedDomains[i] = strings.ToLower(strings.TrimSpace(d))
		if !domainRe.MatchString(p.AllowedDomains[i]) {
			f.Add("allowed_domains", domain.CodeValidation, "%q is not a domain", d)
		}
	}
	if p.GroupsClaim == "" {
		p.GroupsClaim = "groups"
	}
	f.MaxLen("groups_claim", p.GroupsClaim, 64)
	return f.Err()
}

func (s *Service) CreateProvider(ctx context.Context, in domain.ProviderCreate) (*domain.IdentityProvider, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if in.Kind == "local" {
		return nil, fieldErr("kind", "the local provider already exists")
	}
	p := &domain.IdentityProvider{ID: in.ID, Kind: in.Kind, DisplayName: in.DisplayName, Issuer: emptyNil(in.Issuer),
		ClientID: emptyNil(in.ClientID), ClientSecretEnv: emptyNil(in.ClientSecretEnv), TenantID: emptyNil(in.TenantID),
		AllowedDomains: in.AllowedDomains, GroupsClaim: in.GroupsClaim, AutoProvision: true, Enabled: true}
	if in.AutoProvision != nil {
		p.AutoProvision = *in.AutoProvision
	}
	if in.Enabled != nil {
		p.Enabled = *in.Enabled
	}
	if p.AllowedDomains == nil {
		p.AllowedDomains = []string{}
	}
	if err := validateProvider(p); err != nil {
		return nil, err
	}
	if err := s.store.InTx(ctx, func(r *postgres.Repo) error { return r.CreateProvider(ctx, p) }); err != nil {
		return nil, err
	}
	return s.GetProvider(ctx, p.ID)
}

func (s *Service) UpdateProvider(ctx context.Context, id string, rev int64, in domain.ProviderUpdate) (*domain.IdentityProvider, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if s.managed.providers[id] {
		return nil, domain.Errorf(domain.CodePermissionDenied, "identity provider %s %s", id, errManaged)
	}
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		p, err := r.GetProvider(ctx, id, true)
		if err != nil {
			return err
		}
		if rev != 0 && rev != p.Revision {
			return domain.Errorf(domain.CodeRevisionMismatch, "provider is at revision %d", p.Revision)
		}
		if p.Kind == "local" && in.Enabled.Set && !in.Enabled.Value {
			return fieldErr("enabled", "the local provider cannot be disabled; super admins must always be able to sign in")
		}
		in.DisplayName.Apply(&p.DisplayName)
		in.Issuer.ApplyNullable(&p.Issuer)
		in.ClientID.ApplyNullable(&p.ClientID)
		in.ClientSecretEnv.ApplyNullable(&p.ClientSecretEnv)
		in.TenantID.ApplyNullable(&p.TenantID)
		in.AllowedDomains.Apply(&p.AllowedDomains)
		in.GroupsClaim.Apply(&p.GroupsClaim)
		in.AutoProvision.Apply(&p.AutoProvision)
		in.Enabled.Apply(&p.Enabled)
		p.Issuer, p.ClientID, p.ClientSecretEnv, p.TenantID = emptyNil(p.Issuer), emptyNil(p.ClientID), emptyNil(p.ClientSecretEnv), emptyNil(p.TenantID)
		if p.AllowedDomains == nil {
			p.AllowedDomains = []string{}
		}
		if err := validateProvider(p); err != nil {
			return err
		}
		return r.UpdateProvider(ctx, p)
	})
	if err != nil {
		return nil, err
	}
	return s.GetProvider(ctx, id)
}

func (s *Service) DeleteProvider(ctx context.Context, id string) error {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return err
	}
	if id == "local" {
		return domain.Errorf(domain.CodeInUse, "the local provider cannot be deleted")
	}
	if s.managed.providers[id] {
		return domain.Errorf(domain.CodePermissionDenied, "identity provider %s %s", id, errManaged)
	}
	r := s.store.Read()
	p, err := r.GetProvider(ctx, id, false)
	if err != nil {
		return err
	}
	if p.UserCount > 0 {
		return domain.Errorf(domain.CodeInUse, "provider %s still has %d user(s); delete or move them first", id, p.UserCount)
	}
	return s.store.InTx(ctx, func(r *postgres.Repo) error { return r.DeleteProvider(ctx, id) })
}

func emptyNil(s *string) *string {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil
	}
	v := strings.TrimSpace(*s)
	return &v
}
