package service

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/Incheon21/blockchain-paper/backend/internal/fabric"
	"github.com/Incheon21/blockchain-paper/backend/internal/model"
	"github.com/Incheon21/blockchain-paper/backend/internal/oracle"
	"github.com/Incheon21/blockchain-paper/backend/internal/store"
)

// ledger ga bisa jawab, api balikin 503 tanpa ngarang putusan
var ErrLedgerUnavailable = errors.New("ledger unavailable")

// oracle nolak VERIFY pake 4xx (misalnya 409), ini error bukan putusan
type OracleRejectedError struct{ Status int }

func (e *OracleRejectedError) Error() string {
	return fmt.Sprintf("oracle rejected the request (%d)", e.Status)
}

type ErrBadInput struct{ Msg string }

func (e *ErrBadInput) Error() string { return e.Msg }

type Verification struct {
	Ledger     fabric.Client
	Oracle     oracle.Client
	Store      store.Store
	Challenges *attestation.ChallengeBook
	Policy     attestation.Policy
	// jam buat cek umur atestasi (nil = time.Now)
	Now func() time.Time
	// batas waktu panggilan oracle
	OracleTimeout time.Duration
	// buat nyamarin pelaku
	Salt []byte
	Log  *slog.Logger
}

type VerifyInput struct {
	IssuerMSP string
	DiplomaID string
	Digest    string
	// label pelaku yang udah disamarin buat log audit
	Actor string
}

// label tetap dari subject keycloak yang ga bisa dibalikin, atau "anonymous"
func (v *Verification) Pseudonym(sub string) string {
	if sub == "" {
		return "anonymous"
	}
	m := hmac.New(sha256.New, v.Salt)
	m.Write([]byte(sub))
	return "u:" + hex.EncodeToString(m.Sum(nil))[:24]
}

func (v *Verification) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

func (v *Verification) Verify(ctx context.Context, in VerifyInput) (model.VerifyResult, error) {
	if !model.IDPattern.MatchString(in.IssuerMSP) || !model.IDPattern.MatchString(in.DiplomaID) {
		return model.VerifyResult{}, &ErrBadInput{"issuerMSP and diplomaId must be 1-128 characters of letters, digits, '-' or '_'"}
	}
	in.Digest = lower(in.Digest)
	if !model.DigestPattern.MatchString(in.Digest) {
		return model.VerifyResult{}, &ErrBadInput{"documentDigest must be a SHA-256 hex digest (64 hex characters)"}
	}
	reg, err := v.Ledger.VerifyDiploma(ctx, in.IssuerMSP, in.DiplomaID, in.Digest)
	if err != nil {
		if ce, ok := fabric.AsError(err); ok && ce.Code == fabric.CodeBadArgument {
			return model.VerifyResult{}, &ErrBadInput{ce.Message}
		}
		return model.VerifyResult{}, fmt.Errorf("%w: %v", ErrLedgerUnavailable, err)
	}
	req := attestation.Request{Purpose: attestation.PurposeVerify, IssuerMSP: in.IssuerMSP, DiplomaID: in.DiplomaID, DocumentDigest: in.Digest}
	// oracle ditanya cuma kalo jawabannya ngaruh
	evidence := attestation.Result{}
	if reg.Found && reg.Status == "ACTIVE" && reg.DocumentMatch {
		var herr error
		evidence, herr = v.fetchEvidence(ctx, &req)
		if herr != nil {
			return model.VerifyResult{}, herr
		}
	}
	report := attestation.Combine(req, attestation.RegistryResult{
		Found: reg.Found, DocumentMatch: reg.DocumentMatch, Status: reg.Status,
		IssuerRegistered: reg.IssuerRegistered, IssuerEnabled: reg.IssuerEnabled, ReplacedBy: reg.ReplacedBy,
	}, evidence)
	verdict := MapVerdict(report)
	res := buildResult(verdict, report, reg, v.Ledger.Network(), v.now())
	actor := in.Actor
	if actor == "" {
		actor = "anonymous"
	}
	if _, err := v.Store.AppendAudit(ctx, actor, in.DiplomaID, in.IssuerMSP, verdict, v.now()); err != nil {
		// verifikator tetep dapet jawaban walaupun log-nya gagal, tapi errornya dicatet
		v.log().Error("audit append failed", "err", err)
	}
	return res, nil
}

func (v *Verification) log() *slog.Logger {
	if v.Log != nil {
		return v.Log
	}
	return slog.Default()
}

func buildResult(verdict string, r attestation.Report, reg fabric.Registry, network string, at time.Time) model.VerifyResult {
	c := model.Checks{
		Found: r.Found, DocumentMatch: r.DocumentMatch, IssuerRegistered: r.IssuerRegistered, IssuerEnabled: r.IssuerEnabled,
		AcademicEvidence: string(r.EvidenceStatus), AcademicStatus: string(r.AcademicStatus),
	}
	if c.AcademicEvidence == "" {
		c.AcademicEvidence = "NOT_CHECKED"
	}
	if r.Found {
		st := r.RegistryStatus
		c.RegistryStatus = &st
		if reg.Version > 0 {
			ver := reg.Version
			c.Version = &ver
		}
	}
	if r.ReplacedBy != "" {
		rb := r.ReplacedBy
		c.ReplacedBy = &rb
	}
	return model.VerifyResult{Verdict: verdict, Checks: c, Message: Message(verdict, r), VerifiedAt: at.UTC().Format(time.RFC3339), Network: network}
}

// minta atestasi VERIFY baru terus dicek pake kunci dari ledger. gagal apapun hasilnya bukan VALID
func (v *Verification) fetchEvidence(ctx context.Context, req *attestation.Request) (attestation.Result, error) {
	ch, err := v.Challenges.Issue()
	if err != nil {
		return attestation.Result{Status: attestation.Unavailable}, nil
	}
	req.Challenge = ch
	octx, cancel := context.WithTimeout(ctx, v.oracleTimeout())
	defer cancel()
	resp, err := v.Oracle.Attest(octx, oracle.Request{
		Purpose: oracle.PurposeVerify, IssuerMSP: req.IssuerMSP, DiplomaID: req.DiplomaID, DocumentDigest: req.DocumentDigest, Challenge: ch,
	})
	if err != nil {
		v.log().Warn("oracle attest failed", "err", err)
		var rej *oracle.RejectedError
		if oracle.IsHardError(err) && errors.As(err, &rej) {
			return attestation.Result{}, &OracleRejectedError{Status: rej.Status}
		}
		return attestation.Result{Status: attestation.Unavailable}, nil
	}
	keys, err := v.Ledger.ReadOracleKeys(ctx, req.IssuerMSP)
	if err != nil {
		v.log().Warn("read oracle keys failed", "err", err)
		return attestation.Result{Status: attestation.Unavailable}, nil
	}
	ver := attestation.NewVerifier(v.Policy)
	ver.Now = v.Now
	TrustKeys(ver, req.IssuerMSP, keys)
	res := ver.Verify(resp.Envelope, *req)
	if res.Status == attestation.Valid && !v.Challenges.Consume(ch) {
		res = attestation.Result{Status: attestation.ChallengeMismatch}
	}
	return res, nil
}

func (v *Verification) oracleTimeout() time.Duration {
	if v.OracleTimeout > 0 {
		return v.OracleTimeout
	}
	return 10 * time.Second
}

// masukin kunci penerbit yang belum dicabut dari ledger ke verifier
func TrustKeys(ver *attestation.Verifier, issuerMSP string, keys []fabric.OracleKey) {
	for _, k := range keys {
		if k.RevokedAt != "" {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(k.PublicKey)
		if err != nil {
			continue
		}
		_ = ver.TrustKey(issuerMSP, k.KeyID, ed25519.PublicKey(raw))
	}
}

func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'F' {
			b[i] = c + 32
		}
	}
	return string(b)
}
