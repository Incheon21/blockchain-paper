package registry

import (
	"crypto/ed25519"
	"encoding/base64"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// Freshness policy applied against the transaction timestamp. Same numbers as
// attestation.DefaultPolicy (MaxAge 5m, ClockSkew 1m), fixed here so a change to
// a library default cannot silently change endorsement behavior.
const (
	attestationMaxAge    = 5 * time.Minute
	attestationClockSkew = time.Minute
)

// verifiedAttestation is what an accepted ISSUE attestation contributes to a
// transaction. holderRef is used for the PDC only and must never be written to
// public state or events.
type verifiedAttestation struct {
	holderRef string
	digest    string
	challenge string
}

// verifyIssueAttestation checks the attestation in the transient map against
// (mspID, diplomaID, documentHash) and returns its holder pseudonym and digest.
//
// Keys come from the ledger, time from the transaction timestamp, and the
// challenge must not have been stored by an earlier transaction. It writes
// nothing; the caller stores the challenge with consumeChallenge once every
// other check has passed.
//
// The chaincode did not choose the challenge, so it reads the claimed value
// from the envelope (attestation.PeekChallenge) to build the request.
// attestation.Verify then authenticates the payload, and single use is enforced
// through the stored challenge. That the oracle echoed a challenge the backend
// generated for this request is the backend's check, not the chaincode's.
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

// consumeChallenge records the challenge as used, with the transaction ID as
// value, so later transactions (and Fabric's MVCC check for concurrent ones)
// reject it.
func (a *verifiedAttestation) consumeChallenge(ctx contractapi.TransactionContextInterface, txID string) error {
	if err := ctx.GetStub().PutState(challengeKey(ctx, a.challenge), []byte(txID)); err != nil {
		return internal("write challenge: %w", err)
	}
	return nil
}

func challengeKey(ctx contractapi.TransactionContextInterface, challenge string) string {
	// The challenge is validated hex before this is called, so key creation
	// cannot fail on content; a failure would be a stub fault.
	key, err := ctx.GetStub().CreateCompositeKey("challenge", []string{challenge})
	if err != nil {
		panic("create challenge key: " + err.Error())
	}
	return key
}

// trustLedgerKeys loads the issuer's registered, non-revoked oracle keys.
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
