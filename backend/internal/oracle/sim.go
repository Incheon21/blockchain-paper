package oracle

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/Incheon21/blockchain-paper/backend/internal/model"
)

// oracle simulasi buat tes sama ORACLE_MOCK=1. punya tabel siakad kecil dan tanda tangannya beneran
type Sim struct {
	// nil = time.Now
	Now      func() time.Time
	Validity time.Duration
	KeyID    string

	mu         sync.Mutex
	priv       ed25519.PrivateKey
	pub        ed25519.PublicKey
	holderKey  []byte
	claimsKey  []byte
	students   map[string]model.Claims // siakad bohongan per nim, semuanya lulus
	diplomaNIM map[string]string
	available  bool
	// jumlah panggilan /attest per tujuan
	Calls map[string]int
}

func NewSim(keyID string) *Sim {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	hk, ck := make([]byte, 32), make([]byte, 32)
	_, _ = rand.Read(hk)
	_, _ = rand.Read(ck)
	return &Sim{
		KeyID: keyID, Validity: 2 * time.Minute, priv: priv, pub: pub, holderKey: hk, claimsKey: ck,
		students: map[string]model.Claims{}, diplomaNIM: map[string]string{}, available: true, Calls: map[string]int{},
	}
}

func (s *Sim) AddStudent(c model.Claims) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.students[c.NIM] = c
}

// false = pura pura mati
func (s *Sim) SetAvailable(up bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.available = up
}

func (s *Sim) PublicKey() string { return base64.StdEncoding.EncodeToString(s.pub) }

func (s *Sim) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Sim) hmacHex(key []byte, msg string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(msg))
	return hex.EncodeToString(m.Sum(nil))
}

func bindingKey(issuerMSP, diplomaID string) string { return issuerMSP + "/" + diplomaID }

// lupain binding ijazah -> nim, jadi VERIFY berikutnya NO_RECORD
func (s *Sim) DeleteHolder(_ context.Context, issuerMSP, diplomaID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls["DELETE_HOLDER"]++
	if !s.available {
		return ErrUnavailable
	}
	delete(s.diplomaNIM, bindingKey(issuerMSP, diplomaID))
	return nil
}

// buat tes: binding-nya masih ada ga
func (s *Sim) HasBinding(issuerMSP, diplomaID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.diplomaNIM[bindingKey(issuerMSP, diplomaID)]
	return ok
}

func (s *Sim) Keys(context.Context) ([]Key, error) {
	return []Key{{KeyID: s.KeyID, PublicKey: s.PublicKey()}}, nil
}

func (s *Sim) Attest(_ context.Context, r Request) (*Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls[r.Purpose]++
	if !s.available {
		return nil, ErrUnavailable
	}
	signer, err := attestation.NewSigner(r.IssuerMSP, s.KeyID, s.priv)
	if err != nil {
		return nil, &RejectedError{Status: 400, Msg: err.Error()}
	}
	req := attestation.Request{Purpose: attestation.Purpose(r.Purpose), IssuerMSP: r.IssuerMSP, DiplomaID: r.DiplomaID, DocumentDigest: r.DocumentDigest, Challenge: r.Challenge}
	var (
		status  = attestation.NoRecord
		reason  = "UNKNOWN_STUDENT"
		binding attestation.Binding
	)
	switch req.Purpose {
	case attestation.PurposeIssue:
		if r.Claims == nil {
			return nil, &RejectedError{Status: 400, Msg: "claims required for ISSUE"}
		}
		c := *r.Claims
		if known, ok := s.students[c.NIM]; ok {
			if strings.EqualFold(known.Name, c.Name) && known.Program == c.Program && known.GraduationDate == c.GraduationDate && known.CertificateNumber == c.CertificateNumber {
				status, reason = attestation.Graduated, "OK"
			} else {
				status, reason = attestation.NotGraduated, "CLAIMS_MISMATCH"
			}
			s.diplomaNIM[bindingKey(r.IssuerMSP, r.DiplomaID)] = c.NIM
		}
		binding = attestation.Binding{HolderRef: s.hmacHex(s.holderKey, c.NIM), ClaimsDigest: s.hmacHex(s.claimsKey, c.NIM+"|"+c.Name+"|"+c.Program+"|"+c.GraduationDate+"|"+c.CertificateNumber)}
	case attestation.PurposeVerify:
		if nim, ok := s.diplomaNIM[bindingKey(r.IssuerMSP, r.DiplomaID)]; ok {
			if _, grad := s.students[nim]; grad {
				status, reason = attestation.Graduated, "OK"
			}
		}
	default:
		return nil, &RejectedError{Status: 400, Msg: "bad purpose"}
	}
	now := s.now()
	raw, err := signer.Sign(req, status, now, now.Add(s.Validity), binding)
	if err != nil {
		return nil, &RejectedError{Status: 400, Msg: err.Error()}
	}
	return &Response{Envelope: raw, AcademicStatus: string(status), Reason: reason}, nil
}

// versi http-nya, buat httptest
func (s *Sim) Handler(apiKey string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, r *http.Request) {
		k, _ := s.Keys(r.Context())
		_ = json.NewEncoder(w).Encode(k)
	})
	mux.HandleFunc("DELETE /holders/{issuerMSP}/{diplomaId}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+apiKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if err := s.DeleteHolder(r.Context(), r.PathValue("issuerMSP"), r.PathValue("diplomaId")); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /attest", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+apiKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req Request
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		resp, err := s.Attest(r.Context(), req)
		if err != nil {
			if rej, ok := err.(*RejectedError); ok {
				w.WriteHeader(rej.Status)
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
	return mux
}

// hapus mahasiswa, jadi VERIFY berikutnya NO_RECORD
func (s *Sim) RemoveStudent(nim string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.students, nim)
}
