package registry

import (
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// UniversityMSP is the only issuer in this initial prototype. This must match
// the deployed network. Adding issuers requires a reviewed contract update.
const UniversityMSP = "UniversityMSP"

var (
	idPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// SmartContract exposes the initial issue/read/verify transactions. Issuer
// registration, revocation, and replacement are reserved for later versions.
type SmartContract struct {
	contractapi.Contract
}

// IssueDiploma records the hash of a finalized PDF. Only a registrar identity
// belonging to UniversityMSP may issue. The caller cannot choose its issuer MSP.
func (s *SmartContract) IssueDiploma(ctx contractapi.TransactionContextInterface, diplomaID, documentHash string) (*Diploma, error) {
	mspID, err := ctx.GetClientIdentity().GetMSPID()
	if err != nil {
		return nil, fmt.Errorf("read caller MSP: %w", err)
	}
	if mspID != UniversityMSP {
		return nil, fmt.Errorf("issuance requires %s membership", UniversityMSP)
	}
	if err := ctx.GetClientIdentity().AssertAttributeValue("role", "registrar"); err != nil {
		return nil, fmt.Errorf("issuance requires role=registrar: %w", err)
	}
	if !hashPattern.MatchString(documentHash) {
		return nil, fmt.Errorf("documentHash must be a lowercase SHA-256 hex digest")
	}
	key, err := diplomaKey(ctx, mspID, diplomaID)
	if err != nil {
		return nil, err
	}
	existing, err := ctx.GetStub().GetState(key)
	if err != nil {
		return nil, fmt.Errorf("read diploma: %w", err)
	}
	if existing != nil {
		return nil, fmt.Errorf("diploma already exists")
	}
	timestamp, err := ctx.GetStub().GetTxTimestamp()
	if err != nil {
		return nil, fmt.Errorf("read transaction timestamp: %w", err)
	}
	if timestamp == nil {
		return nil, fmt.Errorf("transaction timestamp is missing")
	}
	if err := timestamp.CheckValid(); err != nil {
		return nil, fmt.Errorf("invalid transaction timestamp: %w", err)
	}
	now := timestamp.AsTime().UTC().Format(time.RFC3339Nano)
	txID := ctx.GetStub().GetTxID()
	diploma := &Diploma{
		SchemaVersion: SchemaVersion,
		DiplomaID:     diplomaID, IssuerMSP: mspID, DocumentHash: documentHash,
		Status: StatusActive, IssuedAt: now, UpdatedAt: now,
		IssuedTxID: txID, LastTxID: txID,
	}
	data, err := json.Marshal(diploma)
	if err != nil {
		return nil, fmt.Errorf("encode diploma: %w", err)
	}
	if err := ctx.GetStub().PutState(key, data); err != nil {
		return nil, fmt.Errorf("write diploma: %w", err)
	}
	return diploma, nil
}

// ReadDiploma returns a record to a caller allowed to query this Fabric channel.
// A public website will need a backend with a Fabric identity.
func (s *SmartContract) ReadDiploma(ctx contractapi.TransactionContextInterface, issuerMSP, diplomaID string) (*Diploma, error) {
	key, err := diplomaKey(ctx, issuerMSP, diplomaID)
	if err != nil {
		return nil, err
	}
	data, err := ctx.GetStub().GetState(key)
	if err != nil {
		return nil, fmt.Errorf("read diploma: %w", err)
	}
	if data == nil {
		return nil, fmt.Errorf("diploma not found")
	}
	var diploma Diploma
	if err := json.Unmarshal(data, &diploma); err != nil {
		return nil, fmt.Errorf("decode diploma: %w", err)
	}
	return &diploma, nil
}

// VerifyDiploma checks exact-file integrity and active status. An unknown record
// returns an error; a known record with a different hash returns false.
func (s *SmartContract) VerifyDiploma(ctx contractapi.TransactionContextInterface, issuerMSP, diplomaID, candidateHash string) (bool, error) {
	if !hashPattern.MatchString(candidateHash) {
		return false, fmt.Errorf("candidateHash must be a lowercase SHA-256 hex digest")
	}
	diploma, err := s.ReadDiploma(ctx, issuerMSP, diplomaID)
	if err != nil {
		return false, err
	}
	return diploma.Status == StatusActive && diploma.DocumentHash == candidateHash, nil
}

func diplomaKey(ctx contractapi.TransactionContextInterface, issuerMSP, diplomaID string) (string, error) {
	if !idPattern.MatchString(issuerMSP) || !idPattern.MatchString(diplomaID) {
		return "", fmt.Errorf("issuerMSP and diplomaId must contain 1–128 ASCII letters, digits, underscores, or hyphens")
	}
	key, err := ctx.GetStub().CreateCompositeKey("diploma", []string{issuerMSP, diplomaID})
	if err != nil {
		return "", fmt.Errorf("create diploma key: %w", err)
	}
	return key, nil
}
