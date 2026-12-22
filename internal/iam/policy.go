package iam

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/Nevana/cloudIPAM/internal/domain"
	"github.com/Nevana/cloudIPAM/internal/repository/postgres"
)

// ─── Roles and policies ─────────────────────────────────────────────────────

func (s *Service) ListRoles(ctx context.Context) ([]*domain.Role, error) {
	if _, err := principal(ctx); err != nil {
		return nil, err
	}
	return s.store.Read().ListRoles(ctx)
}

// GetPolicy returns the direct bindings of a resource plus those it inherits.
func (s *Service) GetPolicy(ctx context.Context, res domain.ResourceRef) (*domain.Policy, error) {
	if err := validPolicyResource(res); err != nil {
		return nil, err
	}
	if err := s.Require(ctx, domain.PermIAMGetPolicy, res.Kind, res.ID); err != nil {
		return nil, err
	}
	return s.policy(ctx, s.store.Read(), res)
}

func validPolicyResource(res domain.ResourceRef) error {
	if !domain.BindableLevels[res.Kind] {
		return fieldErr("resource.kind", "must be one of root, org, block, stage, subnetwork")
	}
	return validResource(res)
}

func (s *Service) policy(ctx context.Context, r *postgres.Repo, res domain.ResourceRef) (*domain.Policy, error) {
	path, err := r.PathOf(ctx, res.Kind, res.ID)
	if err != nil {
		return nil, err
	}
	rows, err := r.BindingsOnPath(ctx, path)
	if err != nil {
		return nil, err
	}
	if res.Name, err = r.ResourceName(ctx, res.Kind, res.ID); err != nil {
		return nil, err
	}
	pol := &domain.Policy{Resource: res, Bindings: []domain.Binding{}, Inherited: []domain.InheritedBinding{}}
	direct := map[string]*domain.Binding{}
	inherited := map[string]*domain.InheritedBinding{}
	names := map[string]string{}
	for _, b := range rows {
		if b.Level == res.Kind && b.ID == res.ID {
			if direct[b.Role] == nil {
				direct[b.Role] = &domain.Binding{Role: b.Role}
			}
			direct[b.Role].Members = append(direct[b.Role].Members, b.Member)
			continue
		}
		key := string(b.Level) + "/" + b.ID + "/" + b.Role
		if inherited[key] == nil {
			if _, ok := names[string(b.Level)+b.ID]; !ok {
				names[string(b.Level)+b.ID], _ = r.ResourceName(ctx, b.Level, b.ID)
			}
			inherited[key] = &domain.InheritedBinding{From: domain.ResourceRef{Kind: b.Level, ID: b.ID, Name: names[string(b.Level)+b.ID]}, Role: b.Role}
		}
		inherited[key].Members = append(inherited[key].Members, b.Member)
	}
	for _, b := range direct {
		pol.Bindings = append(pol.Bindings, *b)
	}
	sort.Slice(pol.Bindings, func(i, j int) bool { return pol.Bindings[i].Role < pol.Bindings[j].Role })
	for _, b := range inherited {
		pol.Inherited = append(pol.Inherited, *b)
	}
	sort.Slice(pol.Inherited, func(i, j int) bool {
		a, b := pol.Inherited[i], pol.Inherited[j]
		if domain.Depth[a.From.Kind] != domain.Depth[b.From.Kind] {
			return domain.Depth[a.From.Kind] < domain.Depth[b.From.Kind]
		}
		return a.Role < b.Role
	})
	pol.Etag = etagOf(pol.Bindings)
	return pol, nil
}

func etagOf(bindings []domain.Binding) string {
	var lines []string
	for _, b := range bindings {
		for _, m := range b.Members {
			lines = append(lines, b.Role+" "+m.Type+":"+m.ID)
		}
	}
	sort.Strings(lines)
	h := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(h[:8])
}

// SetPolicy replaces the direct bindings of a resource. A non-empty etag must
// match the current policy (optimistic concurrency, as in Cloud IAM).
func (s *Service) SetPolicy(ctx context.Context, in domain.PolicyUpdate) (*domain.Policy, error) {
	if err := validPolicyResource(in.Resource); err != nil {
		return nil, err
	}
	if err := s.Require(ctx, domain.PermIAMSetPolicy, in.Resource.Kind, in.Resource.ID); err != nil {
		return nil, err
	}
	var f domain.FieldErrors
	clean := []domain.Binding{}
	for i, b := range in.Bindings {
		if !strings.HasPrefix(b.Role, "roles/") {
			f.Add(fmt.Sprintf("bindings[%d].role", i), domain.CodeValidation, "must be a role id like roles/ipam.viewer")
		}
		seen := map[string]bool{}
		nb := domain.Binding{Role: b.Role}
		for _, m := range b.Members {
			if (m.Type != "user" && m.Type != "serviceAccount" && m.Type != "group") || !domain.IsUUID(m.ID) {
				f.Add(fmt.Sprintf("bindings[%d].members", i), domain.CodeValidation, "members must be {type: user|serviceAccount|group, id: <uuid>}")
				continue
			}
			if k := m.Type + m.ID; !seen[k] {
				seen[k] = true
				nb.Members = append(nb.Members, domain.Member{Type: m.Type, ID: strings.ToLower(m.ID)})
			}
		}
		if len(nb.Members) > 0 {
			clean = append(clean, nb)
		}
	}
	if err := f.Err(); err != nil {
		return nil, err
	}
	var out *domain.Policy
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		if err := r.LockPolicy(ctx, in.Resource.Kind, in.Resource.ID); err != nil {
			return err
		}
		cur, err := s.policy(ctx, r, in.Resource)
		if err != nil {
			return err
		}
		if in.Etag != "" && in.Etag != cur.Etag {
			return domain.Errorf(domain.CodeRevisionMismatch, "policy changed since it was read (etag %s); reload and retry", cur.Etag)
		}
		if in.Resource.Kind == domain.LevelRoot {
			if err := s.checkManagedRoot(cur.Bindings, clean); err != nil {
				return err
			}
		}
		if err := r.ReplaceBindings(ctx, in.Resource.Kind, in.Resource.ID, clean); err != nil {
			return err
		}
		out, err = s.policy(ctx, r, in.Resource)
		return err
	})
	return out, err
}
