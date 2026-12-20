// package mockserver itu siakad tiruan sesuai contracts/siakad.openapi.yaml, plus api admin kecil
// buat demo.
//
// datanya sintetis semua. nim sama nama ga pernah masuk log.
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

const (
	StatusGraduated = "GRADUATED"
	StatusActive    = "ACTIVE_STUDENT"
	StatusWithdrawn = "WITHDRAWN"
)

// Institution sama Note ga ikut di respon api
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

// isi respon GET /students/{nim}/graduation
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

type Config struct {
	APIKey string // wajib
	// file json, dibaca ulang pas POST /admin/reload
	SeedPath string
	// kalo diisi cuma layanin mahasiswa satu institusi, jadi bisa jalanin dua instance
	Institution string
	// buka GET /demo sama /demo/students. halamannya ada api key-nya, jangan dinyalain di luar demo
	DemoPanel bool
	// origin yang boleh baca /demo/students, buat fitur "isi dari siakad"
	DemoOrigins []string
	Logger      *slog.Logger
}

type Server struct {
	cfg     Config
	keyHash [32]byte
	log     *slog.Logger

	mu       sync.RWMutex
	students map[string]Student
	seed     map[string]Student   // data awal, buat balikin data kelulusan dari panel
	refs     map[string][]DemoRef // ijazah contoh per nim dari demo-seed, ga ilang pas reload
}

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

// buat tes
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

// baca ulang seed, perubahan dari admin ilang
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

// yang di-log cuma pola route, path aslinya ada nim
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
		// data kelulusan lama dipertahanin kecuali dikasih yang baru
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
