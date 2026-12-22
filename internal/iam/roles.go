package iam

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

var roleNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// ListPermissions is the reference for role editors; any signed-in user may read it.
func (s *Service) ListPermissions(ctx context.Context) ([]domain.PermissionInfo, error) {
	if _, err := principal(ctx); err != nil {
		return nil, err
	}
	out := []domain.PermissionInfo{}
	for _, p := range domain.AllPermissions() {
		out = append(out, domain.PermissionInfo{Name: p, Description: p.Describe()})
	}
	return out, nil
}

// roleID accepts roles/custom.x and the short form custom.x.
func roleID(id string) string {
	if !strings.HasPrefix(id, "roles/") {
		return "roles/" + id
	}
	return id
}

func checkPermissions(f *domain.FieldErrors, perms []string) {
	if len(perms) == 0 {
		f.Add("permissions", domain.CodeValidation, "at least one permission is required")
	}
	known := domain.AllPermissions()
	seen := map[string]bool{}
	for _, p := range perms {
		switch {
		case !slices.Contains(known, domain.Permission(p)):
			f.Add("permissions", domain.CodeValidation, "unknown permission %q (see GET /v1/iam/permissions)", p)
		case seen[p]:
			f.Add("permissions", domain.CodeValidation, "permission %q is listed twice", p)
		}
		seen[p] = true
	}
}

func (s *Service) GetRole(ctx context.Context, id string) (*domain.Role, error) {
	if _, err := principal(ctx); err != nil {
		return nil, err
	}
	return s.store.Read().GetRole(ctx, roleID(id))
}

func (s *Service) CreateRole(ctx context.Context, in domain.RoleCreate) (*domain.Role, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	var f domain.FieldErrors
	if !roleNameRe.MatchString(in.Name) {
		f.Add("name", domain.CodeValidation, "must be lowercase letters, digits and hyphens, at most 63 characters")
	}
	if f.Required("title", in.Title) {
		f.MaxLen("title", in.Title, 128)
	}
	f.MaxLen("description", in.Description, 512)
	checkPermissions(&f, in.Permissions)
	if err := f.Err(); err != nil {
		return nil, err
	}
	role := &domain.Role{ID: "roles/custom." + in.Name, Title: in.Title, Description: in.Description, Permissions: in.Permissions}
	if err := s.store.Read().CreateRole(ctx, role); err != nil {
		if domain.IsCode(err, domain.CodeDuplicate) {
			return nil, domain.Errorf(domain.CodeDuplicate, "a role with this name already exists")
		}
		return nil, err
	}
	return s.store.Read().GetRole(ctx, role.ID)
}

// UpdateRole changes a custom role. The change applies at once to every binding
// and is audited with the old and new permission lists by the database trigger.
func (s *Service) UpdateRole(ctx context.Context, id string, in domain.RoleUpdate) (*domain.Role, error) {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	var f domain.FieldErrors
	domain.AnySet(&f, in.Title.Set, in.Description.Set, in.Permissions.Set)
	domain.NotNull(&f, "title", in.Title)
	domain.NotNull(&f, "description", in.Description)
	domain.NotNull(&f, "permissions", in.Permissions)
	if in.Title.Set && !in.Title.Null && f.Required("title", in.Title.Value) {
		f.MaxLen("title", in.Title.Value, 128)
	}
	f.MaxLen("description", in.Description.Value, 512)
	if in.Permissions.Set && !in.Permissions.Null {
		checkPermissions(&f, in.Permissions.Value)
	}
	if err := f.Err(); err != nil {
		return nil, err
	}
	id = roleID(id)
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		role, err := r.GetRole(ctx, id)
		if err != nil {
			return err
		}
		if role.Builtin {
			return domain.Errorf(domain.CodePermissionDenied, "built-in roles cannot be changed")
		}
		in.Title.Apply(&role.Title)
		in.Description.Apply(&role.Description)
		in.Permissions.Apply(&role.Permissions)
		return r.UpdateRole(ctx, role)
	})
	if err != nil {
		return nil, err
	}
	return s.store.Read().GetRole(ctx, id)
}

func (s *Service) DeleteRole(ctx context.Context, id string) error {
	if err := s.RequireSuperAdmin(ctx); err != nil {
		return err
	}
	id = roleID(id)
	return s.store.InTx(ctx, func(r *postgres.Repo) error {
		role, err := r.GetRole(ctx, id)
		if err != nil {
			return err
		}
		if role.Builtin {
			return domain.Errorf(domain.CodePermissionDenied, "built-in roles cannot be deleted")
		}
		if n, err := r.RoleBindingCount(ctx, id); err != nil {
			return err
		} else if n > 0 {
			return domain.Errorf(domain.CodeInUse, "the role is used by %d binding(s); remove them first", n)
		}
		return r.DeleteRole(ctx, id)
	})
}
