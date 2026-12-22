package service

import (
	"context"
	"slices"
	"strconv"

	"github.com/Nevana/cloudIPAM/internal/domain"
)

const maxExport = 100_000

func validAuditQuery(q *domain.AuditQuery) error {
	var f domain.FieldErrors
	switch q.ResourceKind {
	case "", "root":
		if q.ResourceID != "" && q.ResourceKind == "root" {
			f.Add("resource_id", domain.CodeValidation, "must be empty for the root")
		}
	default:
		if !slices.Contains(domain.AuditKinds, q.ResourceKind) {
			f.Add("resource_kind", domain.CodeValidation, "unknown resource kind %q", q.ResourceKind)
		}
		if q.ResourceID == "" {
			f.Add("resource_id", domain.CodeValidation, "is required with resource_kind")
		}
		if slices.Contains(domain.HierarchyAuditKinds, q.ResourceKind) && !domain.IsUUID(q.ResourceID) {
			f.Add("resource_id", domain.CodeValidation, "must be a UUID")
		}
	}
	for _, k := range q.Kinds {
		if !slices.Contains(domain.AuditKinds, k) {
			f.Add("kind", domain.CodeValidation, "unknown kind %q", k)
		}
	}
	for _, a := range q.Actions {
		if _, ok := domain.AuditActions[a]; !ok {
			f.Add("action", domain.CodeValidation, "unknown action %q", a)
		}
	}
	if q.Since != nil && q.Until != nil && !q.Since.Before(*q.Until) {
		f.Add("until", domain.CodeValidation, "must be after since")
	}
	return f.Err()
}

// ListAudit returns history newest first, limited to what the caller may read.
// Snapshots are left out; changes summarise updates field by field.
func (s *Service) ListAudit(ctx context.Context, q domain.AuditQuery) (domain.Page[*domain.AuditEvent], error) {
	if err := validAuditQuery(&q); err != nil {
		return domain.Page[*domain.AuditEvent]{}, err
	}
	scope, err := s.authz.AuditScope(ctx)
	if err != nil {
		return domain.Page[*domain.AuditEvent]{}, err
	}
	events, err := s.store.Read().ListAudit(ctx, q, scope)
	if err != nil {
		return domain.Page[*domain.AuditEvent]{}, err
	}
	page := domain.Page[*domain.AuditEvent]{Items: events}
	if len(events) > q.Limit {
		page.Items = events[:q.Limit]
		c := strconv.FormatInt(page.Items[q.Limit-1].ID, 10)
		page.NextCursor = &c
	}
	for _, e := range page.Items {
		summarise(e, false)
	}
	return page, nil
}

// GetAudit returns one event with its before/after snapshots.
func (s *Service) GetAudit(ctx context.Context, id int64) (*domain.AuditEvent, error) {
	scope, err := s.authz.AuditScope(ctx)
	if err != nil {
		return nil, err
	}
	e, err := s.store.Read().GetAudit(ctx, id)
	if err != nil {
		if domain.IsCode(err, domain.CodeNotFound) && !scope.All {
			return nil, domain.Errorf(domain.CodePermissionDenied, "audit event %d is not visible to you (or does not exist)", id)
		}
		return nil, err
	}
	if !scope.Allows(e.Resource.Kind, e.Path) {
		return nil, domain.Errorf(domain.CodePermissionDenied, "audit event %d is not visible to you (or does not exist)", id)
	}
	summarise(e, true)
	return e, nil
}

// ExportAudit streams every matching event (with snapshots) to emit.
func (s *Service) ExportAudit(ctx context.Context, q domain.AuditQuery, emit func(*domain.AuditEvent) error) error {
	q.Limit, q.Cursor = 1000, ""
	if err := validAuditQuery(&q); err != nil {
		return err
	}
	scope, err := s.authz.AuditScope(ctx)
	if err != nil {
		return err
	}
	for n := 0; n < maxExport; {
		events, err := s.store.Read().ListAudit(ctx, q, scope)
		if err != nil {
			return err
		}
		more := len(events) > q.Limit
		if more {
			events = events[:q.Limit]
		}
		for _, e := range events {
			summarise(e, true)
			if err := emit(e); err != nil {
				return err
			}
			n++
		}
		if !more || len(events) == 0 {
			return nil
		}
		q.Cursor = strconv.FormatInt(events[len(events)-1].ID, 10)
	}
	return nil
}

// RecordCapacityHistory writes today's capacity history; the leader calls it hourly.
func (s *Service) RecordCapacityHistory(ctx context.Context) error {
	return s.store.Read().RecordCapacityHistory(ctx)
}

// PurgeAudit applies the retention setting.
func (s *Service) PurgeAudit(ctx context.Context) (int64, error) {
	return s.store.Read().PurgeAudit(ctx)
}

func summarise(e *domain.AuditEvent, keepSnapshots bool) {
	e.Changes = []domain.FieldChange{}
	if e.Action == "update" {
		e.Changes = domain.DiffRows(e.Before, e.After)
	}
	if !keepSnapshots {
		e.Before, e.After = nil, nil
	}
}
