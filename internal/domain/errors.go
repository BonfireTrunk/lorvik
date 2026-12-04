package domain

import (
	"errors"
	"fmt"
)

// Sentinel errors. Transport layers map these to status codes; the CLI maps
// them to exit codes and advice. Wrap them with context, never return bare.
var (
	ErrNotFound          = errors.New("not found")
	ErrVersionConflict   = errors.New("version conflict")
	ErrClaimedByOther    = errors.New("claimed by another actor")
	ErrNotClaimant       = errors.New("caller does not hold the claim")
	ErrLockHeld          = errors.New("lock held")
	ErrInvalidTransition = errors.New("invalid status transition")
	ErrUnauthorized      = errors.New("unauthorized")
	ErrForbidden         = errors.New("forbidden")
	// ErrRowsMoved says the rows a request locked are no longer the ones it
	// chose them by: it asks for the whole transaction to run again. It is
	// a version conflict when that fails too.
	ErrRowsMoved = fmt.Errorf("rows changed while they were being locked: %w", ErrVersionConflict)
)

// ValidationError reports one or more field problems. Callers aggregate with
// errors.Join when several fields fail.
type ValidationError struct {
	Field string
	Msg   string
	// Constraint names the database constraint a unique violation hit, for
	// callers that tell a lost race from a bad value. It is never sent to
	// clients: Field is what they see.
	Constraint string
}

func (e *ValidationError) Error() string {
	if e.Field == "" {
		return e.Msg
	}
	return fmt.Sprintf("%s: %s", e.Field, e.Msg)
}

func invalid(field, msg string) error { return &ValidationError{Field: field, Msg: msg} }
