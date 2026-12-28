package domain

import (
	"errors"
	"fmt"
)

// Code is a stable, machine-readable error code (ErrorCode in the OpenAPI spec).
type Code string

const (
	CodeMalformed         Code = "MALFORMED_REQUEST"
	CodeValidation        Code = "VALIDATION_FAILED"
	CodeCIDRInvalid       Code = "CIDR_INVALID"
	CodeCIDRNotCanonical  Code = "CIDR_NOT_CANONICAL"
	CodeCIDRNotContained  Code = "CIDR_NOT_CONTAINED"
	CodeCIDROverlap       Code = "CIDR_OVERLAP"
	CodeCIDROrphans       Code = "CIDR_WOULD_ORPHAN_CHILDREN"
	CodeCIDRRecentlyUsed  Code = "CIDR_RECENTLY_USED" // a warning only
	CodeCapacityExhausted Code = "CAPACITY_EXHAUSTED"
	CodeReferenceInvalid  Code = "REFERENCE_INVALID"
	CodeDuplicate         Code = "DUPLICATE"
	CodeHasChildren       Code = "HAS_CHILDREN"
	CodeInUse             Code = "IN_USE"
	CodeNotFound          Code = "NOT_FOUND"
	CodeRevisionMismatch  Code = "REVISION_MISMATCH"
	CodeInternal          Code = "INTERNAL"
	CodeUnavailable       Code = "UNAVAILABLE"

	CodeUnauthenticated  Code = "UNAUTHENTICATED"
	CodePermissionDenied Code = "PERMISSION_DENIED"
	CodeLastSuperAdmin   Code = "LAST_SUPER_ADMIN"
	CodeTooManyRequests  Code = "TOO_MANY_REQUESTS"
	CodeMFARequired      Code = "MFA_REQUIRED"
	CodeDemoRestricted   Code = "DEMO_RESTRICTED"
)

// FieldError points at one invalid input field.
type FieldError struct {
	Field   string `json:"field"`
	Code    Code   `json:"code"`
	Message string `json:"message"`
}

// Conflict is an existing node that collides with a requested CIDR.
type Conflict struct {
	Kind     Level  `json:"kind"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	CIDR     string `json:"cidr"`
	Relation string `json:"relation"`
}

// Error is the single error type that crosses layer boundaries. The HTTP layer
// renders it as an RFC 9457 problem; anything else becomes INTERNAL.
type Error struct {
	Code      Code
	Detail    string
	Fields    []FieldError
	Conflicts []Conflict
	Err       error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Detail, e.Err)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Detail)
}

func (e *Error) Unwrap() error { return e.Err }

// Errorf builds an *Error with a formatted detail message.
func Errorf(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Detail: fmt.Sprintf(format, args...)}
}

// NotFound is the common 404 for a node of the given kind.
func NotFound(kind Level, id string) *Error {
	return Errorf(CodeNotFound, "%s %q not found", kind, id)
}

// AsError extracts an *Error from err's chain.
func AsError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}

// IsCode reports whether err carries the given code.
func IsCode(err error, code Code) bool {
	e, ok := AsError(err)
	return ok && e.Code == code
}

// FieldErrors accumulates input validation problems.
type FieldErrors []FieldError

func (f *FieldErrors) Add(field string, code Code, format string, args ...any) {
	*f = append(*f, FieldError{Field: field, Code: code, Message: fmt.Sprintf(format, args...)})
}

// Err returns a VALIDATION_FAILED error, or nil if nothing was added.
func (f FieldErrors) Err() error {
	if len(f) == 0 {
		return nil
	}
	return &Error{Code: CodeValidation, Detail: "request failed validation", Fields: f}
}
