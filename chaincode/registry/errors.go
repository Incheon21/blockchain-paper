package registry

import (
	"errors"
	"fmt"
)

// Stable error codes. Every error returned by a transaction starts with one of
// these, followed by ": " and a human-readable message, so the backend can map
// failures without parsing prose. Attestation failures are
// E_ATTESTATION_<OUTCOME>, where OUTCOME is an attestation.EvidenceStatus
// (BAD_SIGNATURE, UNKNOWN_KEY, EXPIRED, ...) or one of the chaincode's own:
// MISSING, NOT_GRADUATED, NO_RECORD, CHALLENGE_REUSED, HOLDER_MISMATCH.
const (
	CodeUnauthorized    = "E_UNAUTHORIZED"
	CodeIssuerDisabled  = "E_ISSUER_DISABLED"
	CodeIssuerUnknown   = "E_ISSUER_UNKNOWN"
	CodeBadArgument     = "E_BAD_ARGUMENT"
	CodeExists          = "E_EXISTS"
	CodeNotFound        = "E_NOT_FOUND"
	CodeInvalidState    = "E_INVALID_STATE"
	CodeHolderHasActive = "E_HOLDER_HAS_ACTIVE"
	// CodeAttestationPrefix is followed by the outcome name.
	CodeAttestationPrefix = "E_ATTESTATION_"
)

var (
	errDiplomaNotFound = coded(CodeNotFound, "diploma not found")
	errIssuerNotFound  = coded(CodeIssuerUnknown, "issuer not found")
	errKeyNotFound     = coded(CodeNotFound, "oracle key not found")
)

type codedError struct {
	code, msg string
}

func (e *codedError) Error() string { return e.code + ": " + e.msg }

// Is makes errors.Is match on the code, so sentinel errors survive wrapping.
func (e *codedError) Is(target error) bool {
	t, ok := target.(*codedError)
	return ok && t.code == e.code && t.msg == e.msg
}

func coded(code, format string, args ...any) error {
	return &codedError{code: code, msg: fmt.Sprintf(format, args...)}
}

// internal wraps an infrastructure failure. These are not part of the stable
// code set: they indicate a peer or ledger problem rather than a bad request.
func internal(format string, args ...any) error {
	return fmt.Errorf("E_INTERNAL: "+format, args...)
}

// CodeOf returns the stable code at the start of err's message, or "".
func CodeOf(err error) string {
	var ce *codedError
	if errors.As(err, &ce) {
		return ce.code
	}
	return ""
}
