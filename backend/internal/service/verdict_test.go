package service

import (
	"strings"
	"testing"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/Incheon21/blockchain-paper/backend/internal/model"
)

// TestMapVerdictTable covers every row of decision D5 as written in the
// VerifyResult description of contracts/backend.openapi.yaml.
func TestMapVerdictTable(t *testing.T) {
	nonValid := []attestation.EvidenceStatus{
		attestation.Unavailable, attestation.Malformed, attestation.UnknownKey, attestation.BadSignature,
		attestation.BindingMismatch, attestation.ChallengeMismatch, attestation.Expired, attestation.Stale,
		attestation.NotYetValid, attestation.PurposeMismatch, "",
	}
	type row struct {
		name   string
		report attestation.Report
		want   string
	}
	var rows []row
	add := func(name string, r attestation.Report, want string) { rows = append(rows, row{name, r, want}) }

	// NOT_FOUND: whatever else is claimed.
	add("not found", attestation.Report{Found: false, RegistryStatus: "NOT_FOUND", EvidenceStatus: attestation.Valid, AcademicStatus: attestation.Graduated}, model.VerdictNotFound)
	add("not found, no evidence", attestation.Report{Found: false, EvidenceStatus: attestation.Unavailable, AcademicStatus: attestation.Inconclusive}, model.VerdictNotFound)

	// REVOKED / SUPERSEDED regardless of match and evidence.
	for _, match := range []bool{true, false} {
		for _, ev := range append([]attestation.EvidenceStatus{attestation.Valid}, nonValid...) {
			add("revoked", attestation.Report{Found: true, DocumentMatch: match, RegistryStatus: "REVOKED", EvidenceStatus: ev, AcademicStatus: attestation.Graduated}, model.VerdictRevoked)
			add("superseded", attestation.Report{Found: true, DocumentMatch: match, RegistryStatus: "SUPERSEDED", ReplacedBy: "new1", EvidenceStatus: ev, AcademicStatus: attestation.Graduated}, model.VerdictSuperseded)
		}
	}

	// INVALID: hash mismatch on an ACTIVE record, whatever the evidence says.
	for _, ev := range append([]attestation.EvidenceStatus{attestation.Valid}, nonValid...) {
		add("hash mismatch", attestation.Report{Found: true, DocumentMatch: false, RegistryStatus: "ACTIVE", EvidenceStatus: ev, AcademicStatus: attestation.Graduated}, model.VerdictInvalid)
	}
	// INVALID: valid evidence that the holder is not a graduate.
	add("not graduated", attestation.Report{Found: true, DocumentMatch: true, RegistryStatus: "ACTIVE", EvidenceStatus: attestation.Valid, AcademicStatus: attestation.NotGraduated}, model.VerdictInvalid)
	add("no record", attestation.Report{Found: true, DocumentMatch: true, RegistryStatus: "ACTIVE", EvidenceStatus: attestation.Valid, AcademicStatus: attestation.NoRecord}, model.VerdictInvalid)

	// INCONCLUSIVE: any evidence failure, even if a (forged) status were present.
	for _, ev := range nonValid {
		for _, st := range []attestation.AcademicStatus{attestation.Inconclusive, attestation.NotGraduated, attestation.NoRecord, attestation.Graduated} {
			add("evidence "+string(ev), attestation.Report{Found: true, DocumentMatch: true, RegistryStatus: "ACTIVE", EvidenceStatus: ev, AcademicStatus: st}, model.VerdictInconclusive)
		}
	}
	add("unknown registry status", attestation.Report{Found: true, DocumentMatch: true, RegistryStatus: "WEIRD", EvidenceStatus: attestation.Valid, AcademicStatus: attestation.Graduated}, model.VerdictInconclusive)
	add("valid evidence but inconclusive status", attestation.Report{Found: true, DocumentMatch: true, RegistryStatus: "ACTIVE", EvidenceStatus: attestation.Valid, AcademicStatus: attestation.Inconclusive}, model.VerdictInconclusive)

	// VALID: the single success row.
	add("valid", attestation.Report{Found: true, DocumentMatch: true, RegistryStatus: "ACTIVE", IssuerRegistered: true, IssuerEnabled: true, EvidenceStatus: attestation.Valid, AcademicStatus: attestation.Graduated}, model.VerdictValid)
	add("valid, issuer disabled", attestation.Report{Found: true, DocumentMatch: true, RegistryStatus: "ACTIVE", IssuerRegistered: true, IssuerEnabled: false, EvidenceStatus: attestation.Valid, AcademicStatus: attestation.Graduated}, model.VerdictValid)

	for _, r := range rows {
		if got := MapVerdict(r.report); got != r.want {
			t.Errorf("%s: MapVerdict(%+v) = %s, want %s", r.name, r.report, got, r.want)
		}
	}
}

// Unavailable evidence must never be reported as INVALID (the oracle-down rule).
func TestOracleFailureNeverInvalid(t *testing.T) {
	for _, ev := range []attestation.EvidenceStatus{attestation.Unavailable, attestation.Expired, attestation.Stale, attestation.BadSignature, attestation.UnknownKey} {
		r := attestation.Report{Found: true, DocumentMatch: true, RegistryStatus: "ACTIVE", EvidenceStatus: ev, AcademicStatus: attestation.Inconclusive}
		if v := MapVerdict(r); v == model.VerdictInvalid || v == model.VerdictValid {
			t.Errorf("%s produced %s", ev, v)
		}
	}
}

func TestMessagesAreBilingual(t *testing.T) {
	for _, v := range []string{model.VerdictValid, model.VerdictInvalid, model.VerdictRevoked, model.VerdictSuperseded, model.VerdictNotFound, model.VerdictInconclusive} {
		m := Message(v, attestation.Report{DocumentMatch: true})
		if !strings.Contains(m, " / ") || len(m) < 60 {
			t.Errorf("%s message is not bilingual plain language: %q", v, m)
		}
	}
	if !strings.Contains(Message(model.VerdictInvalid, attestation.Report{DocumentMatch: false}), "berbeda") {
		t.Error("hash mismatch message should explain the file differs")
	}
	if !strings.Contains(Message(model.VerdictSuperseded, attestation.Report{ReplacedBy: "abc123"}), "abc123") {
		t.Error("superseded message should name the replacement")
	}
}
