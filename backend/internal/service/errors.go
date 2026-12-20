package service

import (
	"errors"
	"fmt"
)

// ditolak oracle atau chaincode. Code diisi kalo chaincode yang nolak, Reason dari oracle
type Rejection struct {
	Code    string
	Reason  string
	Message string
}

func (e *Rejection) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Message) }

// ledger atau oracle ga bisa diakses, kerjaannya masih bisa dilanjut dari outbox
type ErrUnavailable struct {
	Dependency string
	DiplomaID  string
	Err        error
}

func (e *ErrUnavailable) Error() string { return e.Dependency + " unavailable: " + e.Err.Error() }
func (e *ErrUnavailable) Unwrap() error { return e.Err }

// dipetain ke status http di api
var (
	ErrForbidden = errors.New("forbidden")
	ErrNotFound  = errors.New("not found")
	ErrConflict  = errors.New("conflict")
)

// buat respon 409
type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string   { return e.Msg }
func (e *ConflictError) Is(t error) bool { return t == ErrConflict }
