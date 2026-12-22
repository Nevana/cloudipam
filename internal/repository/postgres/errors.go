package postgres

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Nevana/cloudIPAM/internal/domain"
)

// Foreign keys that point at admin catalogs. Violating one on insert/update
// means the caller named an unknown slug, which is REFERENCE_INVALID rather
// than NOT_FOUND.
var catalogFKs = map[string]string{
	"orgs_hyperscaler_fk":          "hyperscaler",
	"stages_stage_type_fk":         "stage_type",
	"subnetworks_subnet_type_fk":   "subnet_type",
	"users_provider_fk":            "provider",
	"iam_bindings_role_fkey":       "role",
	"group_mappings_provider_fkey": "provider",
	"group_members_user_id_fkey":   "members",
	"iam_bindings_user_id_fkey":    "members",
	"iam_bindings_group_id_fkey":   "members",
}

var duplicateDetail = map[string]string{
	"orgs_name_uq":               "an org with this name already exists",
	"ip_blocks_name_uq":          "a block with this name already exists in the org",
	"stages_name_uq":             "a stage with this name already exists in the block",
	"subnetworks_name_uq":        "a subnetwork with this name already exists in the stage",
	"secondary_ranges_name_uq":   "a secondary range with this name already exists in the subnetwork",
	"hyperscalers_pkey":          "a hyperscaler with this slug already exists",
	"stage_types_pkey":           "a stage type with this slug already exists",
	"subnet_types_pkey":          "a subnet type with this slug already exists",
	"users_email_uq":             "a user with this email already exists for this identity provider",
	"users_subject_uq":           "this external identity is already linked to another user",
	"groups_name_uq":             "a group with this name already exists",
	"identity_providers_pkey":    "an identity provider with this id already exists",
	"identity_providers_kind_uq": "an identity provider of this kind already exists",
	"alert_silences_uq":          "this alert already has a silence; edit that one",
}

// mapErr translates database errors into domain errors. Constraint names and
// the custom IP00x SQLSTATEs from the migrations are part of this contract.
// Errors that are already domain errors pass through unchanged.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := domain.AsError(err); ok {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &domain.Error{Code: domain.CodeUnavailable, Detail: "request cancelled or timed out", Err: err}
	}

	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		var ce *pgconn.ConnectError
		if errors.As(err, &ce) || pgconn.Timeout(err) {
			return &domain.Error{Code: domain.CodeUnavailable, Detail: "database unavailable", Err: err}
		}
		return err
	}

	e := &domain.Error{Err: err, Detail: pg.Message}
	switch pg.Code {
	case "23P01", "IP003": // exclusion constraint, secondary range vs primary
		e.Code = domain.CodeCIDROverlap
	case "IP001":
		e.Code = domain.CodeCIDRNotContained
	case "IP002":
		e.Code = domain.CodeCIDROrphans
	case "IP007":
		e.Code, e.Detail = domain.CodePermissionDenied, "built-in roles cannot be changed or deleted"
	case "IP006":
		e.Code = domain.CodeValidation
	case "IP005":
		e.Code, e.Detail = domain.CodeInUse, "deletion protection is on"
	case "IP004":
		e.Code, e.Detail = domain.CodeLastSuperAdmin, "at least one active super admin must remain"
	case "23505":
		e.Code = domain.CodeDuplicate
		if d, ok := duplicateDetail[pg.ConstraintName]; ok {
			e.Detail = d
		}
	case "23503":
		switch {
		case strings.HasPrefix(pg.Message, "update or delete"):
			e.Code, e.Detail = domain.CodeInUse, "still referenced by other resources"
		case catalogFKs[pg.ConstraintName] != "":
			field := catalogFKs[pg.ConstraintName]
			e.Code, e.Detail = domain.CodeReferenceInvalid, "unknown "+field
			e.Fields = []domain.FieldError{{Field: field, Code: domain.CodeReferenceInvalid, Message: "does not exist"}}
		default:
			e.Code, e.Detail = domain.CodeNotFound, "parent not found"
		}
	case "23514", "23502", "22001", "22P02", "22023":
		e.Code = domain.CodeValidation
	case "40001", "40P01", "55P03":
		e.Code, e.Detail = domain.CodeUnavailable, "concurrent modification, retry the request"
	default:
		return err
	}
	return e
}
