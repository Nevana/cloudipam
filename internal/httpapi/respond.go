package httpapi

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/reqctx"
)

const maxBody = 1 << 20

var statusOf = map[domain.Code]int{
	domain.CodeMalformed:         http.StatusBadRequest,
	domain.CodeCIDRInvalid:       http.StatusBadRequest,
	domain.CodeValidation:        http.StatusUnprocessableEntity,
	domain.CodeCIDRNotCanonical:  http.StatusUnprocessableEntity,
	domain.CodeCIDRNotContained:  http.StatusUnprocessableEntity,
	domain.CodeReferenceInvalid:  http.StatusUnprocessableEntity,
	domain.CodeCIDROverlap:       http.StatusConflict,
	domain.CodeCIDROrphans:       http.StatusConflict,
	domain.CodeCapacityExhausted: http.StatusConflict,
	domain.CodeDuplicate:         http.StatusConflict,
	domain.CodeHasChildren:       http.StatusConflict,
	domain.CodeInUse:             http.StatusConflict,
	domain.CodeNotFound:          http.StatusNotFound,
	domain.CodeRevisionMismatch:  http.StatusPreconditionFailed,
	domain.CodeUnavailable:       http.StatusServiceUnavailable,
	domain.CodeInternal:          http.StatusInternalServerError,
	domain.CodeUnauthenticated:   http.StatusUnauthorized,
	domain.CodePermissionDenied:  http.StatusForbidden,
	domain.CodeLastSuperAdmin:    http.StatusConflict,
	domain.CodeTooManyRequests:   http.StatusTooManyRequests,
	domain.CodeMFARequired:       http.StatusForbidden,
	domain.CodeDemoRestricted:    http.StatusForbidden,
}

var titleOf = map[domain.Code]string{
	domain.CodeMalformed:         "Malformed request",
	domain.CodeCIDRInvalid:       "CIDR could not be parsed",
	domain.CodeValidation:        "Request failed validation",
	domain.CodeCIDRNotCanonical:  "CIDR has host bits set",
	domain.CodeCIDRNotContained:  "CIDR is not contained in its parent",
	domain.CodeReferenceInvalid:  "Reference to an unknown or disabled entry",
	domain.CodeCIDROverlap:       "CIDR overlaps an existing allocation",
	domain.CodeCIDROrphans:       "Change would leave children outside the CIDR",
	domain.CodeCapacityExhausted: "No free space left in the parent",
	domain.CodeDuplicate:         "Resource already exists",
	domain.CodeHasChildren:       "Resource still has children",
	domain.CodeInUse:             "Resource is still in use",
	domain.CodeNotFound:          "Resource not found",
	domain.CodeRevisionMismatch:  "Revision mismatch",
	domain.CodeUnavailable:       "Service temporarily unavailable",
	domain.CodeInternal:          "Internal error",
	domain.CodeUnauthenticated:   "Authentication required",
	domain.CodePermissionDenied:  "Permission denied",
	domain.CodeLastSuperAdmin:    "At least one super admin must remain",
	domain.CodeTooManyRequests:   "Too many requests",
	domain.CodeMFARequired:       "Multi-factor authentication is required",
	domain.CodeDemoRestricted:    "Not available in the demo",
}

// Problem is the RFC 9457 body (schema Problem in the spec).
type Problem struct {
	Type      string              `json:"type"`
	Title     string              `json:"title"`
	Status    int                 `json:"status"`
	Detail    string              `json:"detail,omitempty"`
	Instance  string              `json:"instance,omitempty"`
	Code      domain.Code         `json:"code"`
	RequestID string              `json:"request_id,omitempty"`
	Errors    []domain.FieldError `json:"errors,omitempty"`
	Conflicts []domain.Conflict   `json:"conflicts,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}

func writeProblem(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error) {
	e, ok := domain.AsError(err)
	if !ok {
		log.ErrorContext(r.Context(), "unhandled error", "err", err, "request_id", reqctx.RequestID(r.Context()))
		e = &domain.Error{Code: domain.CodeInternal, Detail: "an unexpected error occurred"}
	} else if e.Code == domain.CodeInternal || e.Code == domain.CodeUnavailable {
		log.WarnContext(r.Context(), "request failed", "code", e.Code, "err", e, "request_id", reqctx.RequestID(r.Context()))
	}
	status := statusOf[e.Code]
	if status == 0 {
		status = http.StatusInternalServerError
	}
	p := Problem{
		Type:      "https://cloudipam.dev/problems/" + strings.ToLower(strings.ReplaceAll(string(e.Code), "_", "-")),
		Title:     titleOf[e.Code],
		Status:    status,
		Detail:    e.Detail,
		Instance:  r.URL.Path,
		Code:      e.Code,
		RequestID: reqctx.RequestID(r.Context()),
		Errors:    e.Fields,
		Conflicts: e.Conflicts,
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(p)
}

// decode reads a JSON body strictly: unknown fields and trailing data are rejected.
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return malformed("invalid JSON body: %v", err)
	}
	if dec.More() {
		return malformed("invalid JSON body: unexpected data after the object")
	}
	return nil
}

func malformed(format string, args ...any) error {
	return domain.Errorf(domain.CodeMalformed, format, args...)
}

// pathID returns a UUID path value; anything else cannot exist, so it is a 404.
func pathID(r *http.Request, name string, kind domain.Level) (string, error) {
	id := r.PathValue(name)
	if !domain.IsUUID(id) {
		return "", domain.NotFound(kind, id)
	}
	return strings.ToLower(id), nil
}

// ifMatch parses the If-Match header into a revision; 0 means "no condition".
func ifMatch(r *http.Request) (int64, error) {
	h := strings.TrimSpace(r.Header.Get("If-Match"))
	if h == "" || h == "*" {
		return 0, nil
	}
	h = strings.Trim(strings.TrimPrefix(h, "W/"), `"`)
	rev, err := strconv.ParseInt(h, 10, 64)
	if err != nil || rev < 1 {
		return 0, malformed("If-Match must be a quoted revision such as \"7\"")
	}
	return rev, nil
}

func setETag(w http.ResponseWriter, v any) {
	if rv, ok := v.(interface{ Rev() int64 }); ok {
		w.Header().Set("ETag", fmt.Sprintf(`"%d"`, rv.Rev()))
	}
}

func boolParam(r *http.Request, name string) (bool, error) {
	s := r.URL.Query().Get(name)
	if s == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(s)
	if err != nil {
		return false, malformed("%s must be true or false", name)
	}
	return b, nil
}

func intParam(r *http.Request, name string, def, min, max int) (int, error) {
	s := r.URL.Query().Get(name)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < min || n > max {
		return 0, malformed("%s must be an integer between %d and %d", name, min, max)
	}
	return n, nil
}

func pageParams(r *http.Request) (domain.PageRequest, error) {
	limit, err := intParam(r, "limit", 100, 1, 500)
	if err != nil {
		return domain.PageRequest{}, err
	}
	q := r.URL.Query()
	if len(q.Get("q")) > 128 {
		return domain.PageRequest{}, malformed("q must be at most 128 characters")
	}
	p := domain.PageRequest{Limit: limit, Cursor: q.Get("cursor"), Query: q.Get("q")}
	return p, listFilter(r, &p)
}
