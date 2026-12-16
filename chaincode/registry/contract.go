package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// AuthorityMSP is the only organization allowed to register issuers and change
// their enabled flag. It is a bootstrap constant that must match the deployed
// network's authority organization, so there is no "first caller becomes admin"
// initializer to race for.
const AuthorityMSP = "AuthorityMSP"

var (
	errDiplomaNotFound = errors.New("diploma not found")
	errIssuerNotFound  = errors.New("issuer not found")

	idPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Application roles are custom CA-issued certificate attributes named "role".
// They are separate from Fabric's infrastructure admin role.
const (
	RoleRegistrar       = "registrar"
	RoleIssuerAdmin     = "issuerAdmin"
	RoleGovernanceAdmin = "governanceAdmin"
)

// SmartContract exposes issuer governance, issuance, lifecycle, read, and
// verification transactions.
type SmartContract struct {
	contractapi.Contract
}

// IssueDiploma records the hash of a finalized PDF. The caller must hold
// role=registrar and belong to a registered, enabled issuer. The caller cannot
// choose its issuer MSP.
func (s *SmartContract) IssueDiploma(ctx contractapi.TransactionContextInterface, diplomaID, documentHash string) (*Diploma, error) {
	mspID, err := requireEnabledIssuer(ctx, RoleRegistrar)
	if err != nil {
		return nil, err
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
	now, txID, err := txMetadata(ctx)
	if err != nil {
		return nil, err
	}
	diploma := newActiveDiploma(mspID, diplomaID, documentHash, now, txID)
	if err := putDiploma(ctx, key, diploma); err != nil {
		return nil, err
	}
	return diploma, nil
}

// RevokeDiploma marks one of the caller's own active diplomas as revoked. The
// issuer is derived from the caller's identity; a university cannot revoke
// another issuer's records. The reason must come from the allowlist; detailed
// explanations stay off-chain.
func (s *SmartContract) RevokeDiploma(ctx contractapi.TransactionContextInterface, diplomaID, reasonCode string) (*Diploma, error) {
	// Revocation stays available to a disabled issuer: disabling stops new
	// issuance but must not stop an organization from withdrawing its records.
	mspID, err := requireRole(ctx, RoleIssuerAdmin)
	if err != nil {
		return nil, err
	}
	reason, err := parseReasonCode(reasonCode)
	if err != nil {
		return nil, err
	}
	key, diploma, err := getDiploma(ctx, mspID, diplomaID)
	if err != nil {
		return nil, err
	}
	if diploma.Status != StatusActive {
		return nil, fmt.Errorf("invalid state: diploma is %s, only ACTIVE diplomas can be revoked", diploma.Status)
	}
	now, txID, err := txMetadata(ctx)
	if err != nil {
		return nil, err
	}
	diploma.Status = StatusRevoked
	diploma.ReasonCode = reason
	diploma.UpdatedAt = now
	diploma.LastTxID = txID
	if err := putDiploma(ctx, key, diploma); err != nil {
		return nil, err
	}
	return diploma, nil
}

// ReplaceDiploma atomically supersedes one of the caller's active diplomas and
// creates its replacement. Both records are linked. Only ACTIVE originals can
// be replaced; a revoked diploma needs a fresh issuance under the university's
// own approval process.
func (s *SmartContract) ReplaceDiploma(ctx contractapi.TransactionContextInterface, oldDiplomaID, newDiplomaID, newDocumentHash, reasonCode string) (*Diploma, error) {
	// Replacement creates a new active diploma, so the issuer must be enabled.
	mspID, err := requireEnabledIssuer(ctx, RoleIssuerAdmin)
	if err != nil {
		return nil, err
	}
	reason, err := parseReasonCode(reasonCode)
	if err != nil {
		return nil, err
	}
	if !hashPattern.MatchString(newDocumentHash) {
		return nil, fmt.Errorf("newDocumentHash must be a lowercase SHA-256 hex digest")
	}
	if oldDiplomaID == newDiplomaID {
		return nil, fmt.Errorf("replacement must use a new diplomaId")
	}
	oldKey, old, err := getDiploma(ctx, mspID, oldDiplomaID)
	if err != nil {
		return nil, err
	}
	if old.Status != StatusActive {
		return nil, fmt.Errorf("invalid state: diploma is %s, only ACTIVE diplomas can be replaced", old.Status)
	}
	newKey, err := diplomaKey(ctx, mspID, newDiplomaID)
	if err != nil {
		return nil, err
	}
	existing, err := ctx.GetStub().GetState(newKey)
	if err != nil {
		return nil, fmt.Errorf("read diploma: %w", err)
	}
	if existing != nil {
		return nil, fmt.Errorf("replacement diploma already exists")
	}
	now, txID, err := txMetadata(ctx)
	if err != nil {
		return nil, err
	}
	old.Status = StatusSuperseded
	old.ReplacedBy = newDiplomaID
	old.ReasonCode = reason
	old.UpdatedAt = now
	old.LastTxID = txID
	replacement := newActiveDiploma(mspID, newDiplomaID, newDocumentHash, now, txID)
	replacement.Replaces = oldDiplomaID
	replacement.ReasonCode = reason
	if err := putDiploma(ctx, oldKey, old); err != nil {
		return nil, err
	}
	if err := putDiploma(ctx, newKey, replacement); err != nil {
		return nil, err
	}
	return replacement, nil
}

// ReadDiploma returns a record to a caller allowed to query this Fabric channel.
// A public website will need a backend with a Fabric identity.
func (s *SmartContract) ReadDiploma(ctx contractapi.TransactionContextInterface, issuerMSP, diplomaID string) (*Diploma, error) {
	_, diploma, err := getDiploma(ctx, issuerMSP, diplomaID)
	return diploma, err
}

// VerifyDiploma reports what the registry knows about a presented file, as
// separate facts. It does not return an overall "valid" verdict: whether the
// holder actually graduated is outside the ledger and is the job of the signed
// academic attestation. An unknown record returns found=false rather than an
// error; malformed input returns an error.
func (s *SmartContract) VerifyDiploma(ctx contractapi.TransactionContextInterface, issuerMSP, diplomaID, candidateHash string) (*RegistryVerification, error) {
	if !hashPattern.MatchString(candidateHash) {
		return nil, fmt.Errorf("candidateHash must be a lowercase SHA-256 hex digest")
	}
	if _, err := diplomaKey(ctx, issuerMSP, diplomaID); err != nil {
		return nil, err
	}
	result := &RegistryVerification{}
	switch _, issuer, err := getIssuer(ctx, issuerMSP); {
	case err == nil:
		result.IssuerRegistered = true
		result.IssuerEnabled = issuer.Enabled
	case !errors.Is(err, errIssuerNotFound):
		return nil, err
	}
	_, diploma, err := getDiploma(ctx, issuerMSP, diplomaID)
	if errors.Is(err, errDiplomaNotFound) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	result.Found = true
	result.DocumentMatch = diploma.DocumentHash == candidateHash
	result.Status = diploma.Status
	result.ReplacedBy = diploma.ReplacedBy
	return result, nil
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

// requireRole returns the caller's MSP ID after checking its role attribute.
func requireRole(ctx contractapi.TransactionContextInterface, role string) (string, error) {
	mspID, err := ctx.GetClientIdentity().GetMSPID()
	if err != nil {
		return "", fmt.Errorf("read caller MSP: %w", err)
	}
	if err := ctx.GetClientIdentity().AssertAttributeValue("role", role); err != nil {
		return "", fmt.Errorf("operation requires role=%s: %w", role, err)
	}
	return mspID, nil
}

func parseReasonCode(value string) (ReasonCode, error) {
	switch reason := ReasonCode(value); reason {
	case ReasonAdminError, ReasonFraudConfirmed, ReasonDocumentReissued:
		return reason, nil
	default:
		return "", fmt.Errorf("unknown reasonCode %q", value)
	}
}

// txMetadata returns the transaction timestamp in UTC RFC3339 and the
// transaction ID. The timestamp is client-supplied proposal metadata, not a
// trusted time source.
func txMetadata(ctx contractapi.TransactionContextInterface) (string, string, error) {
	timestamp, err := ctx.GetStub().GetTxTimestamp()
	if err != nil {
		return "", "", fmt.Errorf("read transaction timestamp: %w", err)
	}
	if timestamp == nil {
		return "", "", fmt.Errorf("transaction timestamp is missing")
	}
	if err := timestamp.CheckValid(); err != nil {
		return "", "", fmt.Errorf("invalid transaction timestamp: %w", err)
	}
	return timestamp.AsTime().UTC().Format(time.RFC3339Nano), ctx.GetStub().GetTxID(), nil
}

func newActiveDiploma(issuerMSP, diplomaID, documentHash, now, txID string) *Diploma {
	return &Diploma{
		SchemaVersion: SchemaVersion,
		DiplomaID:     diplomaID, IssuerMSP: issuerMSP, DocumentHash: documentHash,
		Status: StatusActive, IssuedAt: now, UpdatedAt: now,
		IssuedTxID: txID, LastTxID: txID,
	}
}

func getDiploma(ctx contractapi.TransactionContextInterface, issuerMSP, diplomaID string) (string, *Diploma, error) {
	key, err := diplomaKey(ctx, issuerMSP, diplomaID)
	if err != nil {
		return "", nil, err
	}
	data, err := ctx.GetStub().GetState(key)
	if err != nil {
		return "", nil, fmt.Errorf("read diploma: %w", err)
	}
	if data == nil {
		return "", nil, errDiplomaNotFound
	}
	var diploma Diploma
	if err := json.Unmarshal(data, &diploma); err != nil {
		return "", nil, fmt.Errorf("decode diploma: %w", err)
	}
	return key, &diploma, nil
}

func putDiploma(ctx contractapi.TransactionContextInterface, key string, diploma *Diploma) error {
	data, err := json.Marshal(diploma)
	if err != nil {
		return fmt.Errorf("encode diploma: %w", err)
	}
	if err := ctx.GetStub().PutState(key, data); err != nil {
		return fmt.Errorf("write diploma: %w", err)
	}
	return nil
}
