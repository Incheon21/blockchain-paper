// Package api implements the REST API of contracts/backend.openapi.yaml.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/auth"
	"github.com/Incheon21/blockchain-paper/backend/internal/config"
	"github.com/Incheon21/blockchain-paper/backend/internal/model"
	"github.com/Incheon21/blockchain-paper/backend/internal/service"
	"github.com/Incheon21/blockchain-paper/backend/internal/store"
)

// TokenValidator validates bearer tokens (auth.Validator implements it).
type TokenValidator interface {
	Validate(ctx context.Context, raw string) (*auth.Principal, error)
}

// Server wires the services to HTTP.
type Server struct {
	Cfg          *config.Config
	Log          *slog.Logger
	Tokens       TokenValidator
	Store        store.Store
	Verification *service.Verification
	Issuance     *service.Issuance
	Shares       *service.Shares
	Erasure      *service.Erasure
	Admin        *service.Admin
	// TrustProxy makes the rate limiter use X-Forwarded-For.
	TrustProxy bool
	// Dev, when not nil, mounts the DEV_AUTH endpoints (/dev/jwks, /dev/users, /dev/token). Only the
	// server binary sets it, and only when DEV_AUTH=1.
	Dev interface{ Mount(*http.ServeMux) }

	limiter *rateLimiter
}

// Handler builds the full handler chain.
func (s *Server) Handler() http.Handler {
	s.limiter = newRateLimiter(s.Cfg.RateLimitPerMinute, s.TrustProxy)
	mux := http.NewServeMux()
	const p = "/api/v1"
	public := func(h http.HandlerFunc) http.Handler {
		return s.rateLimit(s.limitBody(8<<10, h))
	}
	role := func(roles ...string) func(http.HandlerFunc) http.Handler {
		return func(h http.HandlerFunc) http.Handler {
			return s.limitBody(s.Cfg.MaxBodyBytes, s.requireRole(roles, h))
		}
	}
	inst := role(auth.RoleInstitutionRegistrar, auth.RoleInstitutionAdmin)
	registrar := role(auth.RoleInstitutionRegistrar)
	instAdmin := role(auth.RoleInstitutionAdmin)
	student := role(auth.RoleStudent)
	regulator := role(auth.RoleRegulatorAdmin)
	erasers := role(auth.RoleRegulatorAdmin, auth.RoleInstitutionAdmin)

	mux.Handle("GET /healthz", http.HandlerFunc(s.health))
	mux.Handle("POST "+p+"/verify", public(s.verify))
	mux.Handle("GET "+p+"/share/{token}", public(s.shareView))
	mux.Handle("GET "+p+"/share/{token}/pdf", public(s.sharePDF))

	mux.Handle("GET "+p+"/diplomas", inst(s.listDiplomas))
	mux.Handle("POST "+p+"/diplomas", registrar(s.issue))
	mux.Handle("GET "+p+"/diplomas/{id}/pdf", inst(s.diplomaPDF))
	mux.Handle("POST "+p+"/diplomas/{id}/revoke", instAdmin(s.revoke))
	mux.Handle("POST "+p+"/diplomas/{id}/replace", instAdmin(s.replace))

	mux.Handle("GET "+p+"/me/diplomas", student(s.myDiplomas))
	mux.Handle("POST "+p+"/me/diplomas/{id}/share", student(s.createShare))
	mux.Handle("DELETE "+p+"/me/shares/{token}", student(s.revokeShare))

	mux.Handle("GET "+p+"/admin/issuers", regulator(s.listIssuers))
	mux.Handle("POST "+p+"/admin/issuers", regulator(s.registerIssuer))
	mux.Handle("PATCH "+p+"/admin/issuers/{msp}", regulator(s.setIssuer))
	mux.Handle("GET "+p+"/admin/oracle-keys", regulator(s.listKeys))
	mux.Handle("POST "+p+"/admin/oracle-keys", regulator(s.registerKey))
	mux.Handle("DELETE "+p+"/admin/oracle-keys/{issuerMSP}/{keyId}", regulator(s.revokeKey))
	mux.Handle("GET "+p+"/admin/audit", regulator(s.auditTrail))
	mux.Handle("POST "+p+"/admin/audit/verify-chain", regulator(s.verifyChain))
	mux.Handle("POST "+p+"/admin/erasure/{diplomaId}", erasers(s.erase))

	if s.Dev != nil {
		s.Dev.Mount(mux)
	}

	return s.logging(s.securityHeaders(s.cors(mux)))
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.Store.Ping(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "E_DB_DOWN", "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type principalKey struct{}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// requireRole authenticates and authorises. Missing/invalid token: 401.
// Valid token without one of the roles: 403.
func (s *Server) requireRole(roles []string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := bearer(r)
		if raw == "" {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "E_UNAUTHENTICATED", "missing bearer token")
			return
		}
		p, err := s.Tokens.Validate(r.Context(), raw)
		if err != nil {
			s.Log.Info("token rejected")
			_ = err
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			writeError(w, http.StatusUnauthorized, "E_UNAUTHENTICATED", "invalid or expired token")
			return
		}
		if !p.HasAny(roles...) {
			writeError(w, http.StatusForbidden, "E_FORBIDDEN", "your role does not allow this action")
			return
		}
		next(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	}
}

// caller extracts the institution caller and its issuer MSP claim.
func (s *Server) caller(w http.ResponseWriter, r *http.Request) (service.Caller, bool) {
	p := auth.FromContext(r.Context())
	if p == nil || !model.ValidMSP(p.MSP) {
		writeError(w, http.StatusForbidden, "E_FORBIDDEN", "token has no valid msp claim")
		return service.Caller{}, false
	}
	return service.Caller{Sub: p.Subject, MSP: p.MSP}, true
}

func validID(w http.ResponseWriter, id string) bool {
	if !model.IDPattern.MatchString(id) {
		writeError(w, http.StatusBadRequest, "E_BAD_REQUEST", "malformed identifier")
		return false
	}
	return true
}

// ---- public ----

func (s *Server) verify(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IssuerMSP      string `json:"issuerMSP"`
		DiplomaID      string `json:"diplomaId"`
		DocumentDigest string `json:"documentDigest"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	actor := "anonymous"
	if raw := bearer(r); raw != "" { // optional: only used for the pseudonymous audit actor
		p, err := s.Tokens.Validate(r.Context(), raw)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "E_UNAUTHENTICATED", "invalid or expired token")
			return
		}
		actor = s.Verification.Pseudonym(p.Subject)
	}
	res, err := s.Verification.Verify(r.Context(), service.VerifyInput{IssuerMSP: body.IssuerMSP, DiplomaID: body.DiplomaID, Digest: body.DocumentDigest, Actor: actor})
	if err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) shareView(w http.ResponseWriter, r *http.Request) {
	v, err := s.Shares.View(r.Context(), r.PathValue("token"))
	if err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) sharePDF(w http.ResponseWriter, r *http.Request) {
	b, err := s.Shares.PDF(r.Context(), r.PathValue("token"))
	if err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="ijazah.pdf"`)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	_, _ = w.Write(b)
}

// ---- institution ----

func (s *Server) listDiplomas(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	limit, offset := 100, 0
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 500 {
		limit = v
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && v > 0 {
		offset = v
	}
	recs, err := s.Store.ListByIssuer(r.Context(), c.MSP, limit, offset)
	if err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, views(recs))
}

func views(recs []store.DiplomaRecord) []model.DiplomaView {
	out := make([]model.DiplomaView, 0, len(recs))
	for _, r := range recs {
		out = append(out, service.ViewOf(r))
	}
	return out
}

func (s *Server) issue(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok {
		return
	}
	var body struct {
		Claims   model.Claims `json:"claims"`
		Backfill bool         `json:"backfill"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	v, err := s.Issuance.Issue(r.Context(), c, body.Claims, body.Backfill)
	if err != nil {
		s.writeServiceError(w, err, true)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

// diplomaPDF returns the stored PDF of a committed diploma of the caller's
// own issuer. PDFs of uncommitted rows are never released.
func (s *Server) diplomaPDF(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok || !validID(w, r.PathValue("id")) {
		return
	}
	rec, err := s.Store.GetDiploma(r.Context(), r.PathValue("id"))
	if err != nil || rec.IssuerMSP != c.MSP || rec.Status == store.StatusPending {
		s.writeServiceError(w, service.ErrNotFound, false)
		return
	}
	b, err := s.Store.GetPDF(r.Context(), rec.DiplomaID)
	if errors.Is(err, store.ErrNotFound) {
		s.writeServiceError(w, service.ErrNotFound, false)
		return
	}
	if err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="ijazah.pdf"`)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	_, _ = w.Write(b)
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok || !validID(w, r.PathValue("id")) {
		return
	}
	var body struct {
		ReasonCode string `json:"reasonCode"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.Issuance.Revoke(r.Context(), c, r.PathValue("id"), body.ReasonCode); err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"diplomaId": r.PathValue("id"), "status": "REVOKED"})
}

func (s *Server) replace(w http.ResponseWriter, r *http.Request) {
	c, ok := s.caller(w, r)
	if !ok || !validID(w, r.PathValue("id")) {
		return
	}
	var body struct {
		Claims     model.Claims `json:"claims"`
		ReasonCode string       `json:"reasonCode"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	v, err := s.Issuance.Replace(r.Context(), c, r.PathValue("id"), body.Claims, body.ReasonCode)
	if err != nil {
		s.writeServiceError(w, err, true)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// ---- student ----

func (s *Server) myDiplomas(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if p.NIM == "" {
		writeError(w, http.StatusForbidden, "E_FORBIDDEN", "token has no nim claim")
		return
	}
	recs, err := s.Store.ListByNIM(r.Context(), p.NIM)
	if err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, views(recs))
}

func (s *Server) createShare(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if !validID(w, r.PathValue("id")) {
		return
	}
	var body struct {
		ExpiresInHours int `json:"expiresInHours"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	token, exp, err := s.Shares.Create(r.Context(), p.Subject, p.NIM, r.PathValue("id"), body.ExpiresInHours)
	if err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"token": token, "expiresAt": exp.UTC().Format(time.RFC3339)})
}

func (s *Server) revokeShare(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if err := s.Shares.Revoke(r.Context(), p.Subject, r.PathValue("token")); err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- regulator ----

func (s *Server) listIssuers(w http.ResponseWriter, r *http.Request) {
	out, err := s.Admin.ListIssuers(r.Context())
	if err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) registerIssuer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MSPID string `json:"mspId"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	is, err := s.Admin.RegisterIssuer(r.Context(), body.MSPID)
	if err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	writeJSON(w, http.StatusCreated, is)
}

func (s *Server) setIssuer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Enabled == nil {
		writeError(w, http.StatusBadRequest, "E_BAD_REQUEST", "enabled is required")
		return
	}
	is, err := s.Admin.SetIssuerEnabled(r.Context(), r.PathValue("msp"), *body.Enabled)
	if err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, is)
}

func (s *Server) listKeys(w http.ResponseWriter, r *http.Request) {
	out, err := s.Admin.ListOracleKeys(r.Context())
	if err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) registerKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IssuerMSP string `json:"issuerMSP"`
		KeyID     string `json:"keyId"`
		PublicKey string `json:"publicKey"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.Admin.RegisterOracleKey(r.Context(), body.IssuerMSP, body.KeyID, body.PublicKey); err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"issuerMSP": body.IssuerMSP, "keyId": body.KeyID})
}

func (s *Server) revokeKey(w http.ResponseWriter, r *http.Request) {
	if err := s.Admin.RevokeOracleKey(r.Context(), r.PathValue("issuerMSP"), r.PathValue("keyId")); err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) auditTrail(w http.ResponseWriter, r *http.Request) {
	rep, err := s.Admin.Audit(r.Context(), r.URL.Query().Get("diplomaId"), r.URL.Query().Get("issuerMSP"))
	if err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) verifyChain(w http.ResponseWriter, r *http.Request) {
	res, err := s.Admin.VerifyChain(r.Context())
	if err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// ---- erasure (regulator-admin or institution-admin) ----

func (s *Server) erase(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if !validID(w, r.PathValue("diplomaId")) {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &body) {
		return
	}
	if len(body.Reason) > 200 {
		writeError(w, http.StatusBadRequest, "E_BAD_REQUEST", "reason is limited to 200 characters and must not contain personal data")
		return
	}
	actor := service.ErasureActor{Sub: p.Subject, Regulator: p.Roles[auth.RoleRegulatorAdmin], MSP: p.MSP}
	if !actor.Regulator && !model.ValidMSP(p.MSP) {
		writeError(w, http.StatusForbidden, "E_FORBIDDEN", "token has no valid msp claim")
		return
	}
	res, err := s.Erasure.Erase(r.Context(), actor, r.PathValue("diplomaId"), body.Reason)
	if err != nil {
		s.writeServiceError(w, err, false)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
