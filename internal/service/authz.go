package service

import (
	"context"

	"github.com/Nevana/cloudipam/internal/domain"
)

// Authorizer is the IAM boundary the hierarchy service depends on; package
// iam implements it. Keeping it an interface keeps IAM pluggable and lets
// the service run unauthenticated in tests.
type Authorizer interface {
	Require(ctx context.Context, perm domain.Permission, level domain.Level, id string) error
	// RequirePath is Require for a node given by its path, which may hold
	// nodes created earlier in the caller's own, uncommitted transaction.
	RequirePath(ctx context.Context, perm domain.Permission, level domain.Level, path domain.NodePath) error
	RequireSuperAdmin(ctx context.Context) error
	Visibility(ctx context.Context) (Visibility, error)
	PathOf(ctx context.Context, level domain.Level, id string) (domain.NodePath, error)
	AuditScope(ctx context.Context) (domain.AuditScope, error)
}

// Visibility answers "may the caller see this node?" for list filtering.
type Visibility interface {
	SuperAdmin() bool
	CanSee(level domain.Level, p domain.NodePath) bool
	Limited(level domain.Level, p domain.NodePath) bool
	// Scope is the set of children of parent at level that CanSee accepts.
	Scope(level domain.Level, parent domain.NodePath) domain.Scope
}

// AllowAll is an Authorizer that permits everything (tests, tooling).
type AllowAll struct{}

func (AllowAll) Require(context.Context, domain.Permission, domain.Level, string) error { return nil }
func (AllowAll) RequireSuperAdmin(context.Context) error                                { return nil }
func (AllowAll) RequirePath(context.Context, domain.Permission, domain.Level, domain.NodePath) error {
	return nil
}
func (AllowAll) Visibility(context.Context) (Visibility, error) { return allVisible{}, nil }
func (AllowAll) PathOf(context.Context, domain.Level, string) (domain.NodePath, error) {
	return domain.NodePath{}, nil
}
func (AllowAll) AuditScope(context.Context) (domain.AuditScope, error) {
	return domain.AuditScope{All: true}, nil
}

type allVisible struct{}

func (allVisible) SuperAdmin() bool                           { return true }
func (allVisible) CanSee(domain.Level, domain.NodePath) bool  { return true }
func (allVisible) Limited(domain.Level, domain.NodePath) bool { return false }
func (allVisible) Scope(domain.Level, domain.NodePath) domain.Scope {
	return domain.Scope{All: true}
}

// filterVisible keeps the items the caller may see.
func filterVisible[T any](v Visibility, level domain.Level, items []T, path func(T) domain.NodePath) []T {
	if v.SuperAdmin() {
		return items
	}
	out := items[:0:0]
	for _, it := range items {
		if v.CanSee(level, path(it)) {
			out = append(out, it)
		}
	}
	return out
}

// countable reports whether the caller may see the capacity figures of a
// node: super admins always, others only for nodes they hold a read grant
// on (directly or inherited). Nodes visible only as ancestors of a grant
// (Limited) are listed but carry no figures, because their totals would
// reveal the size of children the caller cannot see.
func countable(v Visibility, level domain.Level, p domain.NodePath) bool {
	return v.SuperAdmin() || (v.CanSee(level, p) && !v.Limited(level, p))
}

// showsCapacity reports whether a node's capacity may be shown: the node
// must be countable and so must every child it sums over (childLevel, see
// rules.go). A child path with
// an empty child id only matches grants on the node or above, so the second
// check holds exactly when such a grant also reads the child level; built-in
// roles always do, custom roles may not.
func showsCapacity(v Visibility, level domain.Level, p domain.NodePath) bool {
	if !countable(v, level, p) {
		return false
	}
	child, ok := childLevel[level]
	return !ok || countable(v, child, p)
}
