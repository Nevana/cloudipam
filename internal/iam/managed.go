package iam

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"time"

	"github.com/Nevana/cloudIPAM/internal/auth"
	"github.com/Nevana/cloudIPAM/internal/domain"
	"github.com/Nevana/cloudIPAM/internal/repository/postgres"
	"github.com/Nevana/cloudIPAM/internal/reqctx"
)

// ManagedIAM is IPAM_MANAGED_IAM: identity providers, groups with their IdP
// mappings and root roles, and service accounts the deployment owns.
type ManagedIAM struct {
	IdentityProviders []domain.ProviderCreate `json:"identity_providers"`
	Groups            []ManagedGroup          `json:"groups"`
	ServiceAccounts   []ManagedServiceAccount `json:"service_accounts"`
}

type ManagedGroup struct {
	Name        string                `json:"name"`
	DisplayName string                `json:"display_name"`
	Description string                `json:"description"`
	Mappings    []domain.GroupMapping `json:"mappings"`
	Roles       []string              `json:"roles"` // bound at the root, so they apply everywhere
}

type ManagedServiceAccount struct {
	Name     string   `json:"name"`
	Roles    []string `json:"roles"`     // bound at the root
	TokenEnv string   `json:"token_env"` // variable holding the account's API token; empty: no token
}

// managedTokenName names the API token a managed service account gets.
const managedTokenName = "managed by the deployment"

// managedTokenTTL is pushed out at every startup, so a managed token does not expire while deployed.
const managedTokenTTL = maxTokenTTL * 24 * time.Hour

// managed is what the deployment owns, for the read-only checks.
type managed struct {
	providers map[string]bool // provider ids
	groups    map[string]bool // group ids, whose mappings and root roles are owned too
	accounts  map[string]bool // service account (user) ids, whose root roles are owned too
}

const errManaged = "is managed by the deployment (IPAM_MANAGED_IAM) and cannot be changed here"

// ManageIAM applies IPAM_MANAGED_IAM at startup, as system:deployment, and
// makes those objects read-only through the API. Every API replica calls it
// with the same value; an advisory lock serialises them and only differences
// are written. Objects removed from the value stay, and become editable.
func (s *Service) ManageIAM(ctx context.Context, raw string) error {
	var in ManagedIAM
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return fmt.Errorf("IPAM_MANAGED_IAM: %w", err)
	}
	m := managed{providers: map[string]bool{}, groups: map[string]bool{}, accounts: map[string]bool{}}
	ctx = reqctx.WithActor(ctx, "system:deployment")
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		if err := r.LockManagedIAM(ctx); err != nil {
			return err
		}
		for i, p := range in.IdentityProviders {
			if err := s.manageProvider(ctx, r, p); err != nil {
				return fmt.Errorf("identity_providers[%d] (%s): %w", i, p.ID, err)
			}
			m.providers[p.ID] = true
		}
		for i, g := range in.Groups {
			id, err := manageGroup(ctx, r, g)
			if err != nil {
				return fmt.Errorf("groups[%d] (%s): %w", i, g.Name, err)
			}
			m.groups[id] = true
		}
		for i, a := range in.ServiceAccounts {
			id, err := s.manageServiceAccount(ctx, r, a)
			if err != nil {
				return fmt.Errorf("service_accounts[%d] (%s): %w", i, a.Name, err)
			}
			m.accounts[id] = true
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("IPAM_MANAGED_IAM: %w", err)
	}
	s.managed = m
	return nil
}

func (s *Service) manageProvider(ctx context.Context, r *postgres.Repo, in domain.ProviderCreate) error {
	want := &domain.IdentityProvider{ID: in.ID, Kind: in.Kind, DisplayName: in.DisplayName, Issuer: emptyNil(in.Issuer),
		ClientID: emptyNil(in.ClientID), ClientSecretEnv: emptyNil(in.ClientSecretEnv), TenantID: emptyNil(in.TenantID),
		AllowedDomains: nonNil(in.AllowedDomains), GroupsClaim: in.GroupsClaim, AutoProvision: true, Enabled: true}
	if in.AutoProvision != nil {
		want.AutoProvision = *in.AutoProvision
	}
	if in.Enabled != nil {
		want.Enabled = *in.Enabled
	}
	if in.Kind == "local" {
		return fieldErr("kind", "the local provider always exists and cannot be managed")
	}
	if err := validateProvider(want); err != nil {
		return err
	}
	cur, err := r.GetProvider(ctx, in.ID, true)
	if domain.IsCode(err, domain.CodeNotFound) {
		return r.CreateProvider(ctx, want)
	}
	if err != nil {
		return err
	}
	if cur.Kind != want.Kind {
		return fieldErr("kind", fmt.Sprintf("is %s in the database; the kind cannot change, delete the provider first", cur.Kind))
	}
	if reflect.DeepEqual([]any{cur.DisplayName, cur.Issuer, cur.ClientID, cur.ClientSecretEnv, cur.TenantID, cur.AllowedDomains, cur.GroupsClaim, cur.AutoProvision, cur.Enabled},
		[]any{want.DisplayName, want.Issuer, want.ClientID, want.ClientSecretEnv, want.TenantID, want.AllowedDomains, want.GroupsClaim, want.AutoProvision, want.Enabled}) {
		return nil
	}
	return r.UpdateProvider(ctx, want)
}

// checkRoles normalises roles to roles/<id> and checks they exist, once each.
func checkRoles(ctx context.Context, r *postgres.Repo, f *domain.FieldErrors, roles []string) {
	for i := range roles {
		roles[i] = roleID(roles[i])
	}
	for i, role := range roles {
		if _, err := r.GetRole(ctx, role); err != nil {
			f.Add(fmt.Sprintf("roles[%d]", i), domain.CodeValidation, "unknown role %q (see GET /v1/iam/roles)", role)
		}
		if slices.Index(roles, role) != i {
			f.Add(fmt.Sprintf("roles[%d]", i), domain.CodeValidation, "role %q is listed twice", role)
		}
	}
}

func manageGroup(ctx context.Context, r *postgres.Repo, in ManagedGroup) (string, error) {
	want := &domain.Group{Name: in.Name, DisplayName: in.DisplayName, Description: in.Description}
	var f domain.FieldErrors
	validateGroup(&f, want, nil, in.Mappings)
	checkRoles(ctx, r, &f, in.Roles)
	for i, m := range in.Mappings {
		if _, err := r.GetProvider(ctx, m.Provider, false); err != nil {
			f.Add(fmt.Sprintf("mappings[%d].provider", i), domain.CodeValidation, "unknown identity provider %q", m.Provider)
		}
	}
	if err := f.Err(); err != nil {
		return "", err
	}
	id, err := r.GroupIDByName(ctx, in.Name)
	if err != nil {
		return "", err
	}
	if id == "" {
		if id, err = r.CreateGroup(ctx, want); err != nil {
			return "", err
		}
	} else {
		cur, err := r.GetGroup(ctx, id, true)
		if err != nil {
			return "", err
		}
		if cur.DisplayName != want.DisplayName || cur.Description != want.Description {
			want.ID = id
			if err := r.UpdateGroup(ctx, want); err != nil {
				return "", err
			}
		}
	}
	providers, groups := make([]string, len(in.Mappings)), make([]string, len(in.Mappings))
	for i, m := range in.Mappings {
		providers[i], groups[i] = m.Provider, m.ExternalGroup
	}
	if err := r.SyncMappings(ctx, id, providers, groups); err != nil {
		return "", err
	}
	return id, r.SyncRootRoles(ctx, "group_id", id, nonNil(in.Roles))
}

func (s *Service) manageServiceAccount(ctx context.Context, r *postgres.Repo, in ManagedServiceAccount) (string, error) {
	var f domain.FieldErrors
	if !serviceNameRe.MatchString(in.Name) {
		f.Add("name", domain.CodeValidation, "must look like sa-<name>: lowercase letters, digits and hyphens, at most 59 characters")
	}
	checkRoles(ctx, r, &f, in.Roles)
	token := ""
	if in.TokenEnv != "" {
		token = os.Getenv(in.TokenEnv)
		switch {
		case !envNameRe.MatchString(in.TokenEnv):
			f.Add("token_env", domain.CodeValidation, "must name an environment variable")
		case len(token) < 32 || len(token) > 512 || bytes.ContainsAny([]byte(token), " \t\r\n"):
			// The value itself is never logged.
			f.Add("token_env", domain.CodeValidation, "%s must hold a token of 32 to 512 characters without spaces", in.TokenEnv)
		}
	}
	if err := f.Err(); err != nil {
		return "", err
	}
	email := in.Name + serviceEmailDomain
	id, err := r.ServiceAccountIDByEmail(ctx, email)
	if err != nil {
		return "", err
	}
	if id == "" {
		if id, err = r.CreateUser(ctx, &domain.User{Provider: "local", Email: email, DisplayName: in.Name, IsServiceAccount: true}, nil); err != nil {
			return "", err
		}
	} else if u, err := r.GetUser(ctx, id, true); err != nil {
		return "", err
	} else if u.Disabled { // disabled before the deployment took it over; the API can no longer enable it
		u.Disabled = false
		if err := r.UpdateUser(ctx, u); err != nil {
			return "", err
		}
	}
	if err := r.SyncRootRoles(ctx, "user_id", id, nonNil(in.Roles)); err != nil {
		return "", err
	}
	if token == "" {
		return id, nil
	}
	created, err := r.SyncManagedToken(ctx, id, managedTokenName, auth.HashToken(token), time.Now().Add(managedTokenTTL))
	if err == nil && created {
		s.security(ctx, "TOKEN_CREATED", "system:deployment", id, in.Name,
			map[string]any{"name": managedTokenName, "service_account": in.Name})
	}
	return id, err
}

// checkManagedRoot refuses a root policy that adds or removes a binding of
// a principal whose root roles the deployment owns.
func (s *Service) checkManagedRoot(cur, next []domain.Binding) error {
	owned := func(typ, id string) bool {
		if typ == "group" {
			return s.managed.groups[id]
		}
		return s.managed.accounts[id]
	}
	set := func(bs []domain.Binding) map[[3]string]bool {
		out := map[[3]string]bool{}
		for _, b := range bs {
			for _, m := range b.Members {
				if owned(m.Type, m.ID) {
					typ := m.Type
					if typ == "serviceAccount" {
						typ = "user"
					}
					out[[3]string{b.Role, typ, m.ID}] = true
				}
			}
		}
		return out
	}
	if !reflect.DeepEqual(set(cur), set(next)) {
		return domain.Errorf(domain.CodePermissionDenied, "the root roles of a managed group or service account %s", errManaged)
	}
	return nil
}
