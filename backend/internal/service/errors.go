package service

import (
	"errors"
	"fmt"
)

// Rejection is a business-rule refusal by the oracle pipeline or the
// chaincode. Code is a chaincode code (E_*) when the chaincode refused;
// Reason is the oracle's unsigned hint (OK, CLAIMS_MISMATCH, ...), if any.
type Rejection struct {
	Code    string
	Reason  string
	Message string
}

func (e *Rejection) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Message) }

// ErrUnavailable means the ledger or oracle could not be reached; the work is
// recoverable from the outbox.
type ErrUnavailable struct {
	Dependency string
	DiplomaID  string
	Err        error
}

func (e *ErrUnavailable) Error() string { return e.Dependency + " unavailable: " + e.Err.Error() }
func (e *ErrUnavailable) Unwrap() error { return e.Err }

// Sentinel errors mapped to HTTP statuses by the API layer.
var (
	ErrForbidden = errors.New("forbidden")
	ErrNotFound  = errors.New("not found")
	ErrConflict  = errors.New("conflict")
)

// ConflictError carries a message for 409 responses.
type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string   { return e.Msg }
func (e *ConflictError) Is(t error) bool { return t == ErrConflict }
