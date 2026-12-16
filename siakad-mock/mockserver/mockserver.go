// Package mockserver is a synthetic SIAKAD (academic information system) used
// for the diploma-verification prototype. It implements the REST contract in
// contracts/siakad.openapi.yaml plus a small admin API for demos.
//
// All data is synthetic. NIM and names are never written to logs.
package mockserver

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Student statuses defined by the SIAKAD contract.
const (
	StatusGraduated = "GRADUATED"
	StatusActive    = "ACTIVE_STUDENT"
	StatusWithdrawn = "WITHDRAWN"
)

// Student is one seed record. Institution and Note are not part of the API
// response.
type Student struct {
	Institution       string  `json:"institution"`
	NIM               string  `json:"nim"`
	Name              string  `json:"name"`
	Program           string  `json:"program"`
	Status            string  `json:"status"`
	GraduationDate    *string `json:"graduationDate"`
	CertificateNumber *string `json:"certificateNumber"`
	Note              string  `json:"note,omitempty"`
}

// graduation is the response body of GET /students/{nim}/graduation.
type graduation struct {
	NIM               string  `json:"nim"`
	Name              string  `json:"name"`
	Program           string  `json:"program"`
	Status            string  `json:"status"`
	GraduationDate    *string `json:"graduationDate"`
	CertificateNumber *string `json:"certificateNumber"`
}

type seedFile struct {
	Students []Student `json:"students"`
}

var nimPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)

// Config configures a Server.
type Config struct {
	APIKey string // required
	// SeedPath is the JSON seed file reloaded by POST /admin/reload.
	SeedPath string
	// Institution, when non-empty, restricts this instance to the students of
	// one institution (for example ITBMSP), so two instances can play two
	// separate institutions. Empty serves every institution.
	Institution string
	// DemoPanel serves the control panel at GET /demo and the student list at
	// GET /demo/students. DEMO ONLY: the page embeds the API key, so this must
	// never be enabled outside a throwaway demo stack (cmd gate: SIAKAD_DEMO_PANEL=1).
	DemoPanel bool
	// DemoOrigins are browser origins (for example http://localhost:5173) allowed to read GET /demo/students with
	// the API key, so the demo frontend can offer "fill the form from SIAKAD". Demo panel only.
	DemoOrigins []string
	Logger      *slog.Logger
}

// Server holds the in-memory student table.
type Server struct {
	cfg     Config
	keyHash [32]byte
	log     *slog.Logger

	mu       sync.RWMutex
	students map[string]Student
	seed     map[string]Student   // as loaded; used by the demo panel to restore graduation data
	refs     map[string][]DemoRef // demo panel only: sample diplomas per NIM, pushed by the demo seed; survives /admin/reload
}

// New builds a server from the seed file at cfg.SeedPath.
func New(cfg Config) (*Server, error) {
	if cfg.APIKey == "" {
		return nil, errors.New("mockserver: API key is required")
	}
	s := &Server{cfg: cfg, keyHash: sha256.Sum256([]byte(cfg.APIKey)), log: cfg.Logger}
	if s.log == nil {
		s.log = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

// NewFromStudents builds a server from in-memory records (tests).
func NewFromStudents(apiKey string, students []Student) (*Server, error) {
	if apiKey == "" {
		return nil, errors.New("mockserver: API key is required")
	}
	s := &Server{cfg: Config{APIKey: apiKey}, keyHash: sha256.Sum256([]byte(apiKey)),
		log: slog.New(slog.NewTextHandler(os.Stderr, nil))}
	if err := s.load(students); err != nil {
		return nil, err
	}
	return s, nil
}

// Reload re-reads the seed file, discarding admin changes.
func (s *Server) Reload() error {
	raw, err := os.ReadFile(s.cfg.SeedPath)
	if err != nil {
		return fmt.Errorf("read seed: %w", err)
	}
	var f seedFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return fmt.Errorf("parse seed: %w", err)
	}
	return s.load(f.Students)
}

func validStatus(st string) bool {
	return st == StatusGraduated || st == StatusActive || st == StatusWithdrawn
}

func (s *Server) load(list []Student) error {
	m := make(map[string]Student, len(list))
	seed := make(map[string]Student, len(list))
	for _, st := range list {
		if !nimPattern.MatchString(st.NIM) {
			return errors.New("seed: invalid NIM format")
		}
		if !validStatus(st.Status) {
			return errors.New("seed: invalid status")
		}
		if _, dup := m[st.NIM]; dup {
			return errors.New("seed: duplicate NIM")
		}
		if s.cfg.Institution != "" && st.Institution != s.cfg.Institution {
			continue
		}
		m[st.NIM] = st
		seed[st.NIM] = st
	}
	s.mu.Lock()
	s.students = m
	s.seed = seed
	s.mu.Unlock()
	return nil
}

// Handler returns the HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /students/{nim}/graduation", s.auth(s.getGraduation))
	mux.HandleFunc("PUT /admin/students/{nim}/status", s.auth(s.putStatus))
	mux.HandleFunc("POST /admin/reload", s.auth(s.postReload))
	if s.cfg.DemoPanel {
		mux.HandleFunc("GET /demo", s.demoPage)
		mux.HandleFunc("GET /demo/students", s.demoCORS(s.auth(s.demoStudents)))
		mux.HandleFunc("OPTIONS /demo/students", s.demoCORS(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
		mux.HandleFunc("POST /demo/students", s.auth(s.addDemoStudent))
		mux.HandleFunc("PUT /demo/refs", s.auth(s.putDemoRefs))
	}
	return s.logging(mux)
}

func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := sha256.Sum256([]byte(r.Header.Get("X-API-Key")))
		if subtle.ConstantTimeCompare(got[:], s.keyHash[:]) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(c int) { r.code = c; r.ResponseWriter.WriteHeader(c) }

// logging logs the route pattern (never the concrete path, which holds a NIM).
func (s *Server) logging(next http.Handler) http.Handler {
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

func (s *Server) getGraduation(w http.ResponseWriter, r *http.Request) {
	nim := r.PathValue("nim")
	s.mu.RLock()
	st, ok := s.students[nim]
	s.mu.RUnlock()
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	writeJSON(w, http.StatusOK, graduation{
		NIM: st.NIM, Name: st.Name, Program: st.Program, Status: st.Status,
		GraduationDate: st.GraduationDate, CertificateNumber: st.CertificateNumber,
	})
}

type statusUpdate struct {
	Status            string  `json:"status"`
	GraduationDate    *string `json:"graduationDate"`
	CertificateNumber *string `json:"certificateNumber"`
}

func (s *Server) putStatus(w http.ResponseWriter, r *http.Request) {
	nim := r.PathValue("nim")
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var u statusUpdate
	if err := dec.Decode(&u); err != nil || !validStatus(u.Status) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body must be {status, graduationDate?, certificateNumber?} with a valid status"})
		return
	}
	if u.GraduationDate != nil {
		if _, err := time.Parse("2006-01-02", *u.GraduationDate); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "graduationDate must be YYYY-MM-DD"})
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.students[nim]
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	st.Status = u.Status
	if u.Status == StatusGraduated {
		// Keep existing graduation data unless the caller supplies new values.
		if u.GraduationDate != nil {
			st.GraduationDate = u.GraduationDate
		}
		if u.CertificateNumber != nil {
			st.CertificateNumber = u.CertificateNumber
		}
		if st.GraduationDate == nil || st.CertificateNumber == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "GRADUATED needs graduationDate and certificateNumber"})
			return
		}
	} else {
		st.GraduationDate, st.CertificateNumber = nil, nil
	}
	s.students[nim] = st
	writeJSON(w, http.StatusOK, graduation{
		NIM: st.NIM, Name: st.Name, Program: st.Program, Status: st.Status,
		GraduationDate: st.GraduationDate, CertificateNumber: st.CertificateNumber,
	})
}

func (s *Server) postReload(w http.ResponseWriter, _ *http.Request) {
	if s.cfg.SeedPath == "" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "no seed file configured"})
		return
	}
	if err := s.Reload(); err != nil {
		s.log.Error("reload failed", "err", sanitize(err))
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "reload failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "reloaded"})
}

func sanitize(err error) string { return strings.ReplaceAll(err.Error(), "\n", " ") }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
