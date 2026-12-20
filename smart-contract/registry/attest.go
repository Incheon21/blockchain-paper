package registry

import (
	"crypto/ed25519"
	"encoding/base64"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// umur atestasi dihitung dari timestamp transaksi. angkanya ditulis di sini biar perubahan default
// library ga diem diem ngubah endorsement
const (
	attestationMaxAge    = 5 * time.Minute
	attestationClockSkew = time.Minute
)

// hasil atestasi ISSUE yang lolos. holderRef cuma buat private data, jangan ditulis ke state publik
// atau event
type verifiedAttestation struct {
	holderRef string
	digest    string
	challenge string
}

// cek atestasi dari transient map. kunci dari ledger, waktu dari timestamp transaksi, challenge
// harus belum pernah dipake. fungsi ini ga nulis apa apa.
//
// challenge-nya bukan chaincode yang milih, jadi nilainya diintip dari envelope dulu baru dicek
// sama attestation.Verify.
func verifyIssueAttestation(ctx contractapi.TransactionContextInterface, mspID, diplomaID, documentHash string) (*verifiedAttestation, error) {
	transient, err := ctx.GetStub().GetTransient()
	if err != nil {
		return nil, internal("read transient map: %w", err)
	}
	raw := transient[AttestationTransientKey]
	if len(raw) == 0 {
		return nil, coded(CodeAttestationPrefix+"MISSING", "transient entry %q with the attestation envelope is required", AttestationTransientKey)
	}
	txNow, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	challenge, err := attestation.PeekChallenge(raw)
	if err != nil {
		return nil, coded(CodeAttestationPrefix+string(attestation.Malformed), "attestation envelope is malformed")
	}
	verifier := attestation.NewVerifier(attestation.Policy{
		MaxAge: attestationMaxAge, ClockSkew: attestationClockSkew,
		Now: func() time.Time { return txNow },
	})
	if err := trustLedgerKeys(ctx, verifier, mspID); err != nil {
		return nil, err
	}
	req := attestation.Request{
		Purpose: attestation.PurposeIssue, IssuerMSP: mspID, DiplomaID: diplomaID,
		DocumentDigest: documentHash, Challenge: challenge,
	}
	res := verifier.Verify(raw, req)
	if res.Status != attestation.Valid {
		return nil, coded(CodeAttestationPrefix+string(res.Status), "attestation rejected: %s", res.Status)
	}
	switch res.AcademicStatus {
	case attestation.Graduated:
	case attestation.NotGraduated:
		return nil, coded(CodeAttestationPrefix+"NOT_GRADUATED", "the academic oracle does not confirm graduation")
	default:
		return nil, coded(CodeAttestationPrefix+"NO_RECORD", "the academic oracle has no record of the holder")
	}
	used, err := ctx.GetStub().GetState(challengeKey(ctx, challenge))
	if err != nil {
		return nil, internal("read challenge: %w", err)
	}
	if used != nil {
		return nil, coded(CodeAttestationPrefix+"CHALLENGE_REUSED", "attestation challenge was already used")
	}
	return &verifiedAttestation{holderRef: res.HolderRef, digest: res.PayloadDigest, challenge: challenge}, nil
}

// catet challenge udah kepake. transaksi barengan juga ketahan sama mvcc
func (a *verifiedAttestation) consumeChallenge(ctx contractapi.TransactionContextInterface, txID string) error {
	if err := ctx.GetStub().PutState(challengeKey(ctx, a.challenge), []byte(txID)); err != nil {
		return internal("write challenge: %w", err)
	}
	return nil
}

func challengeKey(ctx contractapi.TransactionContextInterface, challenge string) string {
	// challenge udah dicek hex, jadi harusnya key-nya ga mungkin gagal dibikin
	key, err := ctx.GetStub().CreateCompositeKey("challenge", []string{challenge})
	if err != nil {
		panic("create challenge key: " + err.Error())
	}
	return key
}

func trustLedgerKeys(ctx contractapi.TransactionContextInterface, v *attestation.Verifier, issuerMSP string) error {
	keys, err := listOracleKeys(ctx, issuerMSP)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if k.RevokedAt != "" {
			continue
		}
		pub, err := base64.StdEncoding.DecodeString(k.PublicKey)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			return internal("stored oracle key %s is corrupt", k.KeyID)
		}
		if err := v.TrustKey(k.IssuerMSP, k.KeyID, pub); err != nil {
			return internal("trust oracle key %s: %w", k.KeyID, err)
		}
	}
	return nil
}
