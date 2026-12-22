// Package iam implements identity and access management in the style of
// Google Cloud IAM: roles are permission sets, bindings attach a role to a
// user or group on a resource, and a binding applies to that resource and
// everything below it (root → org → block → stage → subnetwork → secondary).
package iam

import (
	"slices"

	"github.com/Nevana/cloudIPAM/internal/domain"
	"github.com/Nevana/cloudIPAM/internal/repository/postgres"
)

// Access is a caller's resolved bindings, evaluated against node paths.
type Access struct {
	super   bool
	anchors []anchor
}

type anchor struct {
	level domain.Level
	id    string
	path  domain.NodePath
	perms map[domain.Permission]bool
}

// NewAccess builds an Access from binding rows (super admins need none).
func NewAccess(super bool, rows []postgres.AccessRow) *Access {
	a := &Access{super: super}
	for _, r := range rows {
		perms := make(map[domain.Permission]bool, len(r.Permissions))
		for _, p := range r.Permissions {
			perms[domain.Permission(p)] = true
		}
		a.anchors = append(a.anchors, anchor{level: r.Level, id: r.ID, path: r.Path, perms: perms})
	}
	return a
}

func (a *Access) SuperAdmin() bool { return a.super }

// inherited reports whether anchor x applies to the node at level/path: the
// anchor is the root, or the node itself or one of its ancestors.
func (x anchor) inherited(level domain.Level, p domain.NodePath) bool {
	if x.level == domain.LevelRoot {
		return true
	}
	return domain.Depth[x.level] <= domain.Depth[level] && p.At(x.level) == x.id
}

// below reports whether anchor x sits strictly below the node at level/path,
// i.e. the node is one of the anchor's ancestors.
func (x anchor) below(level domain.Level, p domain.NodePath) bool {
	if x.level == domain.LevelRoot || level == domain.LevelRoot || level == domain.LevelSecondaryRange {
		return false
	}
	return domain.Depth[x.level] > domain.Depth[level] && x.path.At(level) == p.At(level)
}

// Has reports whether perm is granted on the node at level/path.
//
// Besides inherited grants, a node is readable ("browse") when the caller has
// read access to something below it, so the tree can show the way down to the
// resources a user was granted, like the Cloud console shows a project's ancestry.
func (a *Access) Has(perm domain.Permission, level domain.Level, p domain.NodePath) bool {
	if a.super {
		return true
	}
	for _, x := range a.anchors {
		if x.perms[perm] && x.inherited(level, p) {
			return true
		}
	}
	if get, ok := domain.PermsFor[level]; ok && perm == get.Get {
		return a.browsable(level, p)
	}
	return false
}

// Limited reports whether the node is visible only as an ancestor of a grant.
func (a *Access) Limited(level domain.Level, p domain.NodePath) bool {
	if a.super {
		return false
	}
	get := domain.PermsFor[level].Get
	for _, x := range a.anchors {
		if x.perms[get] && x.inherited(level, p) {
			return false
		}
	}
	return a.browsable(level, p)
}

// Scope lists which children of parent at level CanSee accepts: all of them
// when a grant applies at or above the parent, else the granted ids and the
// ancestors of deeper grants. It must stay in step with Has and browsable.
func (a *Access) Scope(level domain.Level, parent domain.NodePath) domain.Scope {
	if a.super {
		return domain.Scope{All: true}
	}
	get := domain.PermsFor[level].Get
	ids := []string{}
	for _, x := range a.anchors {
		switch {
		case x.perms[get] && x.inherited(level, parent):
			return domain.Scope{All: true}
		case x.perms[get] && x.level == level:
			ids = append(ids, x.id)
		case x.level != domain.LevelRoot && domain.Depth[x.level] > domain.Depth[level] && x.anyGet():
			ids = append(ids, x.path.At(level))
		}
	}
	return domain.Scope{IDs: ids}
}

func (a *Access) browsable(level domain.Level, p domain.NodePath) bool {
	for _, x := range a.anchors {
		if x.below(level, p) && x.anyGet() {
			return true
		}
	}
	return false
}

func (x anchor) anyGet() bool {
	for _, l := range []domain.Level{domain.LevelOrg, domain.LevelBlock, domain.LevelStage, domain.LevelSubnetwork} {
		if x.perms[domain.PermsFor[l].Get] {
			return true
		}
	}
	return false
}

// HoldsAnywhere reports whether perm is granted on any node.
func (a *Access) HoldsAnywhere(perm domain.Permission) bool {
	return a.super || slices.ContainsFunc(a.anchors, func(x anchor) bool { return x.perms[perm] })
}

// CanSee is Has(<level>.get).
func (a *Access) CanSee(level domain.Level, p domain.NodePath) bool {
	return a.Has(domain.PermsFor[level].Get, level, p)
}

// Granted lists the permissions out of want (all known ones if empty) that
// the caller has on the node.
func (a *Access) Granted(level domain.Level, p domain.NodePath, want []domain.Permission) []domain.Permission {
	if len(want) == 0 {
		want = domain.AllPermissions()
	}
	out := []domain.Permission{}
	for _, perm := range want {
		if a.Has(perm, level, p) && !slices.Contains(out, perm) {
			out = append(out, perm)
		}
	}
	return out
}

// AuditScope returns where the caller may read history: everywhere for super
// admins and root grants, otherwise below each node bound with ipam.audit.list.
func (a *Access) AuditScope() domain.AuditScope {
	if a.super {
		return domain.AuditScope{All: true}
	}
	var s domain.AuditScope
	for _, x := range a.anchors {
		if !x.perms[domain.PermAuditList] {
			continue
		}
		switch x.level {
		case domain.LevelRoot:
			s.Hierarchy = true
		case domain.LevelOrg:
			s.Orgs = append(s.Orgs, x.id)
		case domain.LevelBlock:
			s.Blocks = append(s.Blocks, x.id)
		case domain.LevelStage:
			s.Stages = append(s.Stages, x.id)
		case domain.LevelSubnetwork:
			s.Subnetworks = append(s.Subnetworks, x.id)
		}
	}
	return s
}
