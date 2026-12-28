package service

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Nevana/cloudipam/internal/cidr"
	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
)

const maxSilenceReason = 500

// ListAlertSilences returns the silences the caller may see, scoped like the
// alerts they hide; state is "" or "all" for every state.
func (s *Service) ListAlertSilences(ctx context.Context, state string) ([]*domain.AlertSilence, error) {
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	all, err := s.store.Read().AlertSilences(ctx)
	if err != nil {
		return nil, err
	}
	hiding := s.hiding()
	out := []*domain.AlertSilence{}
	for _, x := range all {
		if state != "" && state != "all" && x.State != state {
			continue
		}
		if x = scopeSilence(vis, x); x != nil {
			x.Silencing = hiding[x.ID]
			out = append(out, x)
		}
	}
	return out, nil
}

// hiding is the set of silences that hide an alert in the latest evaluation.
func (s *Service) hiding() map[string]bool {
	out := map[string]bool{}
	if s.evals == nil {
		return out
	}
	for _, a := range s.evals.Current().Alerts {
		if a.Status != nil {
			for _, id := range a.Status.SilencedBy {
				out[id] = true
			}
		}
		for _, n := range a.Scope.Nodes {
			for _, id := range n.SilencedBy {
				out[id] = true
			}
		}
	}
	return out
}

// scopeSilence applies the rule of scopeAlerts to one silence: nil when the
// caller may not see it, the other block reduced to "another org" when only
// one side of an overlap is countable.
func scopeSilence(vis Visibility, x *domain.AlertSilence) *domain.AlertSilence {
	if x.Alertname == domain.AlertSecondaryOverlap {
		if !countable(vis, domain.LevelBlock, x.Path) {
			return nil
		}
		return x
	}
	if x.Alertname != domain.AlertCrossOrgOverlap {
		if !showsCapacity(vis, x.NodeKind, x.Path) {
			return nil
		}
		return x
	}
	own := countable(vis, domain.LevelBlock, x.Path)
	other := x.OtherPath != nil && countable(vis, domain.LevelBlock, *x.OtherPath)
	switch {
	case own && (other || x.OtherPath == nil):
		return x
	case own:
		x.OtherNode, x.OtherNodeName, x.OtherOrg = "", "", anotherOrg
		return x
	case other: // seen from the other side: that block is the node
		x.Node, x.Org, x.NodeName, x.Path = x.OtherNode, x.OtherOrg, x.OtherNodeName, *x.OtherPath
		x.OtherNode, x.OtherNodeName, x.OtherOrg, x.OtherPath = "", "", anotherOrg, nil
		return x
	}
	return nil
}

// AlertSilence returns one silence as the caller may see it.
func (s *Service) AlertSilence(ctx context.Context, id string) (*domain.AlertSilence, error) {
	vis, err := s.authz.Visibility(ctx)
	if err != nil {
		return nil, err
	}
	x, err := s.store.Read().AlertSilence(ctx, id, false)
	if err != nil {
		return nil, err
	}
	if x = scopeSilence(vis, x); x == nil {
		return nil, domain.Errorf(domain.CodeNotFound, "alert silence %q not found", id)
	}
	x.Silencing = s.hiding()[x.ID]
	return x, nil
}

// CreateAlertSilence starts a silence from an alert that is firing now.
func (s *Service) CreateAlertSilence(ctx context.Context, in domain.AlertSilenceCreate) (*domain.AlertSilence, error) {
	var f domain.FieldErrors
	if !slices.Contains(domain.AlertNames, in.Alertname) {
		f.Add("alertname", domain.CodeValidation, "must be one of %s", strings.Join(domain.AlertNames, ", "))
	}
	if !domain.IsUUID(in.Node) {
		f.Add("node", domain.CodeValidation, "must be the id of a block or stage")
	}
	if in.OtherNode != nil && (in.Alertname != domain.AlertCrossOrgOverlap || !domain.IsUUID(*in.OtherNode)) {
		f.Add("other_node", domain.CodeValidation, "is the id of the other block, for IpamCrossOrgOverlap only")
	}
	rule := domain.SilenceRule{Alertname: in.Alertname}
	if secondary := in.Alertname == domain.AlertSecondaryOverlap; secondary != (in.CIDR != nil) {
		f.Add("cidr", domain.CodeValidation, "is the range, required for IpamSecondaryRangeOverlap and for no other alert")
	} else if secondary {
		p, canonical, err := cidr.Parse(*in.CIDR)
		if err != nil || !canonical {
			f.Add("cidr", domain.CodeValidation, "must be a canonical CIDR")
		}
		rule.CIDR = p
	}
	validateSilence(&f, in.Reason, in.ExpiresAt)
	if err := f.Err(); err != nil {
		return nil, err
	}
	in.Node = strings.ToLower(in.Node)
	if in.OtherNode != nil {
		o := strings.ToLower(*in.OtherNode)
		in.OtherNode = &o
	}
	in.Reason = strings.TrimSpace(in.Reason)

	level, ok, err := s.store.Read().NodeKind(ctx, in.Node)
	if err != nil {
		return nil, err
	}
	if !ok { // to anyone but a super admin, a missing node looks like one they may not touch
		if err := s.authz.Require(ctx, domain.PermAlertsSilence, domain.LevelBlock, in.Node); err != nil {
			return nil, err
		}
		return nil, domain.Errorf(domain.CodeNotFound, "no block or stage %q", in.Node)
	}
	if err := s.authz.Require(ctx, domain.PermAlertsSilence, level, in.Node); err != nil {
		return nil, err
	}
	if (in.Alertname == domain.AlertCrossOrgOverlap || in.Alertname == domain.AlertSecondaryOverlap) && level != domain.LevelBlock {
		return nil, domain.Errorf(domain.CodeValidation, "an overlap is silenced on a block, not a stage")
	}
	rule.Node = in.Node
	if in.OtherNode != nil {
		rule.OtherNode = *in.OtherNode
	}
	if !s.firing(rule) {
		return nil, domain.Errorf(domain.CodeValidation, "%s is not firing for this node; start a silence from an alert you see", in.Alertname)
	}
	var id string
	if err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		var err error
		id, err = r.CreateAlertSilence(ctx, level, in)
		return err
	}); err != nil {
		return nil, err
	}
	return s.AlertSilence(ctx, id)
}

// firing reports whether the latest evaluation has an alert the rule matches.
func (s *Service) firing(rule domain.SilenceRule) bool {
	if s.evals == nil {
		return false
	}
	return slices.ContainsFunc(s.evals.Current().Alerts, rule.Matches)
}

// UpdateAlertSilence turns a silence on or off, or changes its reason or end date.
func (s *Service) UpdateAlertSilence(ctx context.Context, id string, rev int64, in domain.AlertSilenceUpdate) (*domain.AlertSilence, error) {
	var f domain.FieldErrors
	domain.AnySet(&f, in.Enabled.Set, in.Reason.Set, in.ExpiresAt.Set)
	domain.NotNull(&f, "enabled", in.Enabled)
	domain.NotNull(&f, "reason", in.Reason)
	if in.Reason.Set && !in.Reason.Null {
		in.Reason.Value = strings.TrimSpace(in.Reason.Value)
		if f.Required("reason", in.Reason.Value) {
			f.MaxLen("reason", in.Reason.Value, maxSilenceReason)
		}
	}
	if in.ExpiresAt.Set && !in.ExpiresAt.Null && !in.ExpiresAt.Value.After(time.Now()) {
		f.Add("expires_at", domain.CodeValidation, "must be in the future")
	}
	if err := f.Err(); err != nil {
		return nil, err
	}
	err := s.store.InTx(ctx, func(r *postgres.Repo) error {
		cur, err := r.AlertSilence(ctx, id, true)
		if err != nil {
			return err
		}
		if err := s.mayManage(ctx, cur); err != nil {
			return err
		}
		if err := checkRevision(rev, cur.Revision); err != nil {
			return err
		}
		in.Enabled.Apply(&cur.Enabled)
		in.Reason.Apply(&cur.Reason)
		in.ExpiresAt.ApplyNullable(&cur.ExpiresAt)
		return r.UpdateAlertSilence(ctx, cur)
	})
	if err != nil {
		return nil, err
	}
	return s.AlertSilence(ctx, id)
}

// DeleteAlertSilence removes a silence; the alert comes back at the next evaluation.
func (s *Service) DeleteAlertSilence(ctx context.Context, id string, rev int64) error {
	return s.store.InTx(ctx, func(r *postgres.Repo) error {
		cur, err := r.AlertSilence(ctx, id, true)
		if err != nil {
			return err
		}
		if err := s.mayManage(ctx, cur); err != nil {
			return err
		}
		if err := checkRevision(rev, cur.Revision); err != nil {
			return err
		}
		return r.DeleteAlertSilence(ctx, id)
	})
}

// mayManage: the permission on the silenced node, or for an overlap on either block.
func (s *Service) mayManage(ctx context.Context, x *domain.AlertSilence) error {
	err := s.authz.RequirePath(ctx, domain.PermAlertsSilence, x.NodeKind, x.Path)
	if err != nil && x.OtherPath != nil && domain.IsCode(err, domain.CodePermissionDenied) {
		err = s.authz.RequirePath(ctx, domain.PermAlertsSilence, domain.LevelBlock, *x.OtherPath)
	}
	return err
}

func validateSilence(f *domain.FieldErrors, reason string, expires *time.Time) {
	if f.Required("reason", reason) {
		f.MaxLen("reason", strings.TrimSpace(reason), maxSilenceReason)
	}
	if expires != nil && !expires.After(time.Now()) {
		f.Add("expires_at", domain.CodeValidation, "must be in the future")
	}
}
