// package service itu bagian http oracle: cek request, nanya siakad, terus tanda tangan atestasi.
package service

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/Incheon21/blockchain-paper/oracle/claims"
	"github.com/Incheon21/blockchain-paper/oracle/siakad"
	"github.com/Incheon21/blockchain-paper/oracle/store"
)

type Options struct {
	APIKey     string
	HolderKey  []byte // kunci hmac holderRef
	ClaimsKey  []byte // kunci hmac claimsDigest
	KeyID      string
	PrivateKey ed25519.PrivateKey
	// msp yang boleh dibikinin atestasi
	Issuers []string
	// client siakad per msp, yang ga ada pake Default
	Siakad  map[string]siakad.Client
	Default siakad.Client
	Store   *store.Store
	// masa berlaku atestasi (default 2 menit)
	TTL          time.Duration
	MaxBodyBytes int64
	Now          func() time.Time // nil = time.Now
	Logger       *slog.Logger     // jangan pernah dikasih nim, nama, atau body
}

type Server struct {
	opt     Options
	keyHash [32]byte
	signers map[string]*attestation.Signer
	pub     ed25519.PublicKey
	log     *slog.Logger
}

func New(opt Options) (*Server, error) {
	switch {
	case opt.APIKey == "":
		return nil, errors.New("service: API key required")
	case len(opt.HolderKey) < 16 || len(opt.ClaimsKey) < 16:
		return nil, errors.New("service: HMAC keys must be at least 16 bytes")
	case len(opt.PrivateKey) != ed25519.PrivateKeySize:
		return nil, errors.New("service: bad signing key")
	case opt.Store == nil:
		return nil, errors.New("service: store required")
	case len(opt.Issuers) == 0:
		return nil, errors.New("service: at least one issuer MSP required")
	case opt.Default == nil && len(opt.Siakad) == 0:
		return nil, errors.New("service: SIAKAD client required")
	}
	if opt.TTL == 0 {
		opt.TTL = 2 * time.Minute
	}
	if opt.MaxBodyBytes == 0 {
		opt.MaxBodyBytes = 16 << 10
	}
	if opt.KeyID == "" {
		opt.KeyID = "oracle-key-1"
	}
	s := &Server{opt: opt, keyHash: sha256.Sum256([]byte(opt.APIKey)),
		signers: map[string]*attestation.Signer{}, log: opt.Logger,
		pub: opt.PrivateKey.Public().(ed25519.PublicKey)}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	for _, msp := range opt.Issuers {
		sg, err := attestation.NewSigner(msp, opt.KeyID, opt.PrivateKey)
		if err != nil {
			return nil, fmt.Errorf("service: issuer %q: %w", msp, err)
		}
		s.signers[msp] = sg
	}
	return s, nil
}

func (s *Server) now() time.Time {
	if s.opt.Now != nil {
		return s.opt.Now()
	}
	return time.Now()
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /keys", s.keys)
	mux.HandleFunc("POST /attest", s.authed(s.attest))
	mux.HandleFunc("DELETE /holders/{issuerMSP}/{diplomaId}", s.authed(s.eraseHolder))
	return s.logged(mux)
}

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(c int) { r.code = c; r.ResponseWriter.WriteHeader(c) }

// satu baris per request: pola route, status, durasi. path asli sama body ga di-log
func (s *Server) logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(rec, r)
		route := r.Pattern
		if route == "" {
			route = "unmatched"
		}
		s.log.Info("request", "route", route, "status", rec.code, "ms", time.Since(start).Milliseconds())
	})
}

func (s *Server) authed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		got := sha256.Sum256([]byte(tok))
		if !ok || subtle.ConstantTimeCompare(got[:], s.keyHash[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	}
}

func (s *Server) keys(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, []map[string]string{{
		"keyId":     s.opt.KeyID,
		"publicKey": base64.StdEncoding.EncodeToString(s.pub),
	}})
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// hapus binding ijazah -> nim. selalu 204 walaupun datanya ga ada. abis itu VERIFY jadi NO_RECORD
func (s *Server) eraseHolder(w http.ResponseWriter, r *http.Request) {
	issuer, id := r.PathValue("issuerMSP"), r.PathValue("diplomaId")
	if !idPattern.MatchString(issuer) || !idPattern.MatchString(id) {
		writeError(w, http.StatusBadRequest, "invalid issuer MSP or diploma id")
		return
	}
	if err := s.opt.Store.Delete(issuer, id); err != nil {
		s.log.Error("erase holder binding failed")
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.log.Info("holder binding erased", "issuer", issuer)
	w.WriteHeader(http.StatusNoContent)
}

type attestRequest struct {
	Purpose        string         `json:"purpose"`
	IssuerMSP      string         `json:"issuerMSP"`
	DiplomaID      string         `json:"diplomaId"`
	DocumentDigest string         `json:"documentDigest"`
	Challenge      string         `json:"challenge"`
	Claims         *claims.Claims `json:"claims"`
}

type attestResponse struct {
	Envelope       json.RawMessage `json:"envelope"`
	AcademicStatus string          `json:"academicStatus"`
	Reason         string          `json:"reason"`
}

// alasan, ga ikut ditandatangani
const (
	reasonOK       = "OK"
	reasonMismatch = "CLAIMS_MISMATCH"
	reasonUnknown  = "UNKNOWN_STUDENT"
	reasonNotYet   = "NOT_YET_GRADUATED"
)

func (s *Server) attest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.opt.MaxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var in attestRequest
	if err := dec.Decode(&in); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeError(w, http.StatusBadRequest, "malformed JSON body")
		return
	}
	if _, err := dec.Token(); err != io.EOF {
		writeError(w, http.StatusBadRequest, "trailing data after JSON body")
		return
	}
	req := attestation.Request{Purpose: attestation.Purpose(in.Purpose), IssuerMSP: in.IssuerMSP,
		DiplomaID: in.DiplomaID, DocumentDigest: in.DocumentDigest, Challenge: in.Challenge}
	if err := req.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	signer, ok := s.signers[req.IssuerMSP]
	if !ok {
		writeError(w, http.StatusBadRequest, "unknown issuer MSP")
		return
	}

	var (
		status attestation.AcademicStatus
		reason string
		bind   attestation.Binding
		err    error
	)
	switch req.Purpose {
	case attestation.PurposeIssue:
		status, reason, bind, err = s.decideIssue(r.Context(), req, in.Claims)
	case attestation.PurposeVerify:
		if in.Claims != nil {
			writeError(w, http.StatusBadRequest, "claims must be absent for VERIFY")
			return
		}
		status, reason, err = s.decideVerify(r.Context(), req)
	}
	if err != nil {
		s.writeDecisionError(w, err)
		return
	}

	observed := s.now()
	envelope, err := signer.Sign(req, status, observed, observed.Add(s.opt.TTL), bind)
	if err != nil {
		s.log.Error("signing failed")
		writeError(w, http.StatusInternalServerError, "signing failed")
		return
	}
	s.log.Info("attested", "purpose", string(req.Purpose), "issuer", req.IssuerMSP,
		"status", string(status), "reason", reason)
	writeJSON(w, http.StatusOK, attestResponse{Envelope: envelope, AcademicStatus: string(status), Reason: reason})
}

type httpError struct {
	code int
	msg  string
}

func (e *httpError) Error() string { return e.msg }

func (s *Server) writeDecisionError(w http.ResponseWriter, err error) {
	var he *httpError
	switch {
	case errors.As(err, &he):
		writeError(w, he.code, he.msg)
	case errors.Is(err, siakad.ErrUnavailable):
		s.log.Warn("siakad unavailable")
		writeError(w, http.StatusServiceUnavailable, "SIAKAD unavailable")
	default:
		s.log.Error("internal error")
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func (s *Server) clientFor(msp string) siakad.Client {
	if c, ok := s.opt.Siakad[msp]; ok {
		return c
	}
	return s.opt.Default
}

func (s *Server) lookup(ctx context.Context, msp, nim string) (siakad.Record, error) {
	c := s.clientFor(msp)
	if c == nil {
		return siakad.Record{}, siakad.ErrUnavailable
	}
	rec, err := c.Lookup(ctx, nim)
	if err != nil {
		if errors.Is(err, siakad.ErrNotFound) {
			return siakad.Record{}, err
		}
		return siakad.Record{}, fmt.Errorf("%w", siakad.ErrUnavailable)
	}
	if rec.NIM != nim {
		// siakad jawab buat mahasiswa yang beda
		return siakad.Record{}, siakad.ErrUnavailable
	}
	return rec, nil
}

func (s *Server) decideIssue(ctx context.Context, req attestation.Request, in *claims.Claims) (attestation.AcademicStatus, string, attestation.Binding, error) {
	var none attestation.Binding
	if in == nil {
		return "", "", none, &httpError{http.StatusBadRequest, "claims are required for ISSUE"}
	}
	c := claims.Normalize(*in)
	if err := claims.Validate(c); err != nil {
		return "", "", none, &httpError{http.StatusBadRequest, "invalid claims"}
	}
	// atestasi ISSUE wajib ada binding apapun statusnya
	bind := attestation.Binding{
		HolderRef:    claims.HMACHex(s.opt.HolderKey, []byte(c.NIM)),
		ClaimsDigest: claims.HMACHex(s.opt.ClaimsKey, claims.Canonical(c)),
	}
	rec, err := s.lookup(ctx, req.IssuerMSP, c.NIM)
	switch {
	case errors.Is(err, siakad.ErrNotFound):
		return attestation.NoRecord, reasonUnknown, bind, nil
	case err != nil:
		return "", "", none, err
	}
	if rec.Status != siakad.StatusGraduated {
		return attestation.NotGraduated, reasonNotYet, bind, nil
	}
	if !claims.Matches(*in, claims.Record{NIM: rec.NIM, Name: rec.Name, Program: rec.Program,
		GraduationDate: rec.GraduationDate, CertificateNumber: rec.CertificateNumber}) {
		return attestation.NotGraduated, reasonMismatch, bind, nil
	}
	err = s.opt.Store.Put(req.DiplomaID, store.Binding{IssuerMSP: req.IssuerMSP, NIM: c.NIM, HolderRef: bind.HolderRef})
	switch {
	case errors.Is(err, store.ErrConflict):
		return "", "", none, &httpError{http.StatusConflict, "diplomaId is already bound to a different holder"}
	case err != nil:
		return "", "", none, err
	}
	return attestation.Graduated, reasonOK, bind, nil
}

func (s *Server) decideVerify(ctx context.Context, req attestation.Request) (attestation.AcademicStatus, string, error) {
	b, found, err := s.opt.Store.Get(req.IssuerMSP, req.DiplomaID)
	if err != nil {
		return "", "", err
	}
	if !found || b.IssuerMSP != req.IssuerMSP {
		return attestation.NoRecord, reasonUnknown, nil
	}
	rec, err := s.lookup(ctx, req.IssuerMSP, b.NIM)
	switch {
	case errors.Is(err, siakad.ErrNotFound):
		return attestation.NoRecord, reasonUnknown, nil
	case err != nil:
		return "", "", err
	}
	if rec.Status != siakad.StatusGraduated {
		return attestation.NotGraduated, reasonNotYet, nil
	}
	return attestation.Graduated, reasonOK, nil
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
