package service

import (
	"regexp"
	"strings"
	"testing"

	"github.com/Incheon21/blockchain-paper/backend/internal/model"
)

var ledgerID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func TestDiplomaIDFollowsCertificateNumber(t *testing.T) {
	cases := []struct {
		cert    string
		version int
		want    string
	}{
		{"ITB/2024/IJZ/000101", 1, "ITB-2024-IJZ-000101"},
		{"ITB/2024/IJZ/000101", 2, "ITB-2024-IJZ-000101-v2"},
		{"  UNIVB/2024/0001 ", 1, "UNIVB-2024-0001"},
		{"ITB // 2023 .. IJZ", 1, "ITB-2023-IJZ"},
	}
	for _, c := range cases {
		got, err := diplomaIDFor(c.cert, c.version)
		if err != nil || got != c.want {
			t.Errorf("diplomaIDFor(%q,%d) = %q, %v; want %q", c.cert, c.version, got, err, c.want)
		}
		if !ledgerID.MatchString(got) {
			t.Errorf("%q is not a valid ledger ID", got)
		}
	}
}

func TestDiplomaIDFallsBackAndStaysWithinLimit(t *testing.T) {
	got, err := diplomaIDFor("///", 1)
	if err != nil || !ledgerID.MatchString(got) || len(got) != 32 {
		t.Fatalf("expected a random 32 character fallback, got %q, %v", got, err)
	}
	long := strings.Repeat("A", 300)
	got, _ = diplomaIDFor(long, 12)
	if len(got) > 128 || !strings.HasSuffix(got, "-v12") || !ledgerID.MatchString(got) {
		t.Fatalf("long number must be shortened to fit, got %d chars %q", len(got), got)
	}
	if model.SanitizeDiplomaID("Ünï/2024") != "n-2024" {
		t.Fatalf("non-ASCII letters must not slip into the ID: %q", model.SanitizeDiplomaID("Ünï/2024"))
	}
}
