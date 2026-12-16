package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/model"
	"github.com/Incheon21/blockchain-paper/backend/internal/store"
)

// APIBasePath is the URL prefix of the REST API (matches the OpenAPI server).
const APIBasePath = "/api/v1"

// Shares manages holder-created share tokens. Only SHA-256(token) is stored.
type Shares struct {
	Store    store.Store
	Verifier *Verification
	Now      func() time.Time
}

func (s *Shares) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func hashToken(t string) []byte {
	h := sha256.Sum256([]byte(t))
	return h[:]
}

// Create makes a share token for a diploma owned by the student (matched by
// the nim claim). hours must be 1..720.
func (s *Shares) Create(ctx context.Context, sub, nim, diplomaID string, hours int) (string, time.Time, error) {
	if hours < 1 || hours > 720 {
		return "", time.Time{}, &ErrBadInput{"expiresInHours must be between 1 and 720"}
	}
	rec, err := s.Store.GetDiploma(ctx, diplomaID)
	if err != nil || nim == "" || rec.NIM != nim || rec.Status == store.StatusPending {
		return "", time.Time{}, ErrNotFound
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	now := s.now()
	exp := now.Add(time.Duration(hours) * time.Hour)
	if err := s.Store.CreateShare(ctx, store.ShareRecord{TokenHash: hashToken(token), DiplomaID: diplomaID, CreatedBy: sub, CreatedAt: now, ExpiresAt: exp}); err != nil {
		return "", time.Time{}, err
	}
	return token, exp, nil
}

// Revoke revokes a token created by sub. Unknown tokens and tokens of other
// users are indistinguishable (ErrNotFound).
func (s *Shares) Revoke(ctx context.Context, sub, token string) error {
	ok, err := s.Store.RevokeShare(ctx, hashToken(token), sub, s.now())
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

func (s *Shares) lookup(ctx context.Context, token string) (*store.ShareRecord, *store.DiplomaRecord, error) {
	if len(token) < 20 || len(token) > 128 {
		return nil, nil, ErrNotFound
	}
	sr, err := s.Store.GetShare(ctx, hashToken(token))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	if sr.RevokedAt != nil || !s.now().Before(sr.ExpiresAt) {
		return nil, nil, ErrNotFound
	}
	rec, err := s.Store.GetDiploma(ctx, sr.DiplomaID)
	if err != nil || rec.Status == store.StatusPending {
		return nil, nil, ErrNotFound
	}
	return sr, rec, nil
}

// View returns the verification result for the shared diploma's stored PDF.
func (s *Shares) View(ctx context.Context, token string) (*model.ShareView, error) {
	sr, rec, err := s.lookup(ctx, token)
	if err != nil {
		return nil, err
	}
	res, err := s.Verifier.Verify(ctx, VerifyInput{IssuerMSP: rec.IssuerMSP, DiplomaID: rec.DiplomaID, Digest: rec.DocumentHash, Actor: "share"})
	if err != nil {
		return nil, err
	}
	return &model.ShareView{Result: res, ExpiresAt: sr.ExpiresAt.UTC().Format(time.RFC3339), PdfURL: APIBasePath + "/share/" + token + "/pdf"}, nil
}

// PDF returns the stored PDF bytes for a valid token.
func (s *Shares) PDF(ctx context.Context, token string) ([]byte, error) {
	_, rec, err := s.lookup(ctx, token)
	if err != nil {
		return nil, err
	}
	b, err := s.Store.GetPDF(ctx, rec.DiplomaID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrNotFound
	}
	return b, err
}
