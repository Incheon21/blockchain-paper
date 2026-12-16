package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/Incheon21/blockchain-paper/backend/internal/service"
)

type errorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Reason    string `json:"reason"`
	DiplomaID string `json:"diplomaId,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, errorBody{Code: code, Message: msg})
}

// decodeJSON reads one JSON object, rejecting trailing data.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "E_TOO_LARGE", "request body too large")
			return false
		}
		writeError(w, http.StatusBadRequest, "E_BAD_REQUEST", "request body must be a JSON object")
		return false
	}
	if dec.More() {
		writeError(w, http.StatusBadRequest, "E_BAD_REQUEST", "unexpected data after JSON object")
		return false
	}
	return true
}

// writeServiceError maps service errors to HTTP. issuance selects the 422
// convention of POST /diplomas and replace: every refusal is a 422 with the
// chaincode code and the oracle reason.
func (s *Server) writeServiceError(w http.ResponseWriter, err error, issuance bool) {
	var (
		bad  *service.ErrBadInput
		rej  *service.Rejection
		un   *service.ErrUnavailable
		orj  *service.OracleRejectedError
		conf *service.ConflictError
	)
	switch {
	case errors.As(err, &bad):
		writeError(w, http.StatusBadRequest, "E_BAD_REQUEST", bad.Msg)
	case errors.Is(err, service.ErrForbidden):
		writeError(w, http.StatusForbidden, "E_FORBIDDEN", "not allowed")
	case errors.Is(err, service.ErrNotFound):
		writeError(w, http.StatusNotFound, "E_NOT_FOUND", "not found")
	case errors.As(err, &conf):
		writeError(w, http.StatusConflict, "E_CONFLICT", conf.Msg)
	case errors.As(err, &rej):
		status := http.StatusUnprocessableEntity
		if !issuance {
			switch rej.Code {
			case "E_UNAUTHORIZED":
				status = http.StatusForbidden
			case "E_NOT_FOUND", "E_ISSUER_UNKNOWN":
				status = http.StatusNotFound
			case "E_BAD_ARGUMENT":
				status = http.StatusBadRequest
			case "E_EXISTS", "E_INVALID_STATE", "E_HOLDER_HAS_ACTIVE":
				status = http.StatusConflict
			}
		}
		writeJSON(w, status, errorBody{Code: rej.Code, Message: rej.Message, Reason: rej.Reason})
	case errors.As(err, &un):
		s.Log.Warn("dependency unavailable", "dependency", un.Dependency, "diplomaId", un.DiplomaID)
		writeJSON(w, http.StatusBadGateway, errorBody{Code: "E_UPSTREAM_UNAVAILABLE", Message: un.Dependency + " is unavailable; an in-progress issuance stays recoverable and is retried automatically", DiplomaID: un.DiplomaID})
	case errors.As(err, &orj):
		s.Log.Error("oracle rejected request", "status", orj.Status)
		writeJSON(w, http.StatusBadGateway, errorBody{Code: "E_ORACLE_REJECTED", Reason: "ORACLE_" + strconv.Itoa(orj.Status), Message: "the academic oracle rejected the verification request"})
	case errors.Is(err, service.ErrLedgerUnavailable):
		writeError(w, http.StatusServiceUnavailable, "E_LEDGER_UNAVAILABLE", "the ledger cannot be reached right now; try again later")
	default:
		s.Log.Error("unhandled error", "err", err)
		writeError(w, http.StatusInternalServerError, "E_INTERNAL", "internal error")
	}
}
