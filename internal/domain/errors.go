// Package domain holds myco's core model: agents, messages, their invariants
// and the repository ports the rest of the system depends on. It has no
// dependency on transport, storage or any third-party package.
package domain

import (
	"errors"
	"fmt"
)

// ErrorCode is a stable, machine-readable error category. Codes are part of
// the public API contract (HTTP responses and CLI JSON errors).
type ErrorCode string

const (
	CodeInvalidArgument  ErrorCode = "invalid_argument"
	CodeNotFound         ErrorCode = "not_found"
	CodeConflict         ErrorCode = "conflict"
	CodeInvalidState     ErrorCode = "invalid_state"
	CodePermissionDenied ErrorCode = "permission_denied"
	CodeUnauthenticated  ErrorCode = "unauthenticated"
	CodeInternal         ErrorCode = "internal"
	// CodeRateLimited: too many calls; try again later (HTTP 429).
	CodeRateLimited ErrorCode = "rate_limited"
	// CodeUnsupported: this hub, computer or component cannot do that (an
	// older version, or a feature off there); not worth retrying (HTTP 501).
	CodeUnsupported ErrorCode = "unsupported"
	// CodeE2ERequired: it needs the workspace's end-to-end encryption on
	// (HTTP 409).
	CodeE2ERequired ErrorCode = "e2e_required"
	// CodeModelUnavailable: the model asked for is not served where the
	// work would run (its CLI goes through another vendor, or that vendor
	// does not list it) (HTTP 422).
	CodeModelUnavailable ErrorCode = "model_unavailable"
)

// Error is a domain error carrying a code and an optional recovery hint.
type Error struct {
	ErrorNode  string
	Code       ErrorCode
	Message    string
	Suggestion string
}

func (e *Error) Error() string { return string(e.Code) + ": " + e.Message }

// WithSuggestion returns a copy of e with a recovery suggestion attached.
func (e *Error) WithSuggestion(format string, args ...any) *Error {
	c := *e
	c.Suggestion = fmt.Sprintf(format, args...)
	return &c
}

// WithErrorNode identifies a statically invalid browser graph node.
func (e *Error) WithErrorNode(id string) *Error { c := *e; c.ErrorNode = id; return &c }

// Errf builds a domain error.
func Errf(code ErrorCode, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// IdentityNameConflict prevents plain audit names from identifying both a
// person and an agent. Conflict is non-retryable in the existing API contract.
func IdentityNameConflict() *Error {
	return Errf(CodeConflict, "name is reserved by an identity in another namespace").
		WithSuggestion("choose a different name: member names must not match agent names or aliases (case-insensitive)")
}

// CodeOf extracts the ErrorCode of err, defaulting to CodeInternal.
func CodeOf(err error) ErrorCode {
	var de *Error
	if errors.As(err, &de) {
		return de.Code
	}
	return CodeInternal
}

// IsCode reports whether err is a domain error with the given code.
func IsCode(err error, code ErrorCode) bool {
	var de *Error
	return errors.As(err, &de) && de.Code == code
}
