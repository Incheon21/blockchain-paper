package registry

import (
	"errors"
	"fmt"
)

// kode error yang tetap, formatnya "KODE: pesan" biar backend ga usah parsing kalimat. yang dari
// atestasi jadi E_ATTESTATION_<HASIL>
const (
	CodeUnauthorized    = "E_UNAUTHORIZED"
	CodeIssuerDisabled  = "E_ISSUER_DISABLED"
	CodeIssuerUnknown   = "E_ISSUER_UNKNOWN"
	CodeBadArgument     = "E_BAD_ARGUMENT"
	CodeExists          = "E_EXISTS"
	CodeNotFound        = "E_NOT_FOUND"
	CodeInvalidState    = "E_INVALID_STATE"
	CodeHolderHasActive = "E_HOLDER_HAS_ACTIVE"
	// diikutin nama hasilnya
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

// biar errors.Is bisa nyocokin dari kode walaupun error-nya dibungkus
func (e *codedError) Is(target error) bool {
	t, ok := target.(*codedError)
	return ok && t.code == e.code && t.msg == e.msg
}

func coded(code, format string, args ...any) error {
	return &codedError{code: code, msg: fmt.Sprintf(format, args...)}
}

// error dari peer atau ledger, bukan salah request
func internal(format string, args ...any) error {
	return fmt.Errorf("E_INTERNAL: "+format, args...)
}

// ambil kode di depan pesan error, "" kalo ga ada
func CodeOf(err error) string {
	var ce *codedError
	if errors.As(err, &ce) {
		return ce.code
	}
	return ""
}
