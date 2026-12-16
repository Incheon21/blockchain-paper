package registry

import (
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/hyperledger/fabric-chaincode-go/v2/pkg/statebased"
	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// RegulatorMSP is the governance organization. Only its identities with
// role=governanceAdmin may register issuers and oracle keys, change the issuer
// enabled flag, and anchor the audit log. It is a bootstrap constant that must
// match the deployed network, so there is no "first caller becomes admin"
// initializer to race for.
const RegulatorMSP = "RegulatorMSP"

var (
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

// AttestationTransientKey is the transient-map entry that carries the attestation
// envelope JSON for IssueDiploma and ReplaceDiploma. Transient data is not part
// of the transaction written to the ledger.
const AttestationTransientKey = "attestation"

// SmartContract exposes issuer governance, oracle keys, issuance, lifecycle,
// read, verification, history and audit-anchor transactions.
type SmartContract struct {
	contractapi.Contract
}

// IssueDiploma records the hash of a finalized PDF. The caller must hold
// role=registrar and belong to a registered, enabled issuer; it cannot choose
// its issuer MSP. The transient map must carry an ISSUE attestation bound to
// (caller MSP, diplomaID, documentHash) that says GRADUATED, was signed by one
// of the issuer's registered, non-revoked oracle keys, is fresh against the
// transaction timestamp, and uses a challenge not seen before. The holder
// pseudonym in the attestation must not already own an ACTIVE diploma.
func (s *SmartContract) IssueDiploma(ctx contractapi.TransactionContextInterface, diplomaID, documentHash string) (*Diploma, error) {
	mspID, err := requireEnabledIssuer(ctx, RoleRegistrar)
	if err != nil {
		return nil, err
	}
	if !hashPattern.MatchString(documentHash) {
		return nil, coded(CodeBadArgument, "documentHash must be a lowercase SHA-256 hex digest")
	}
	key, err := diplomaKey(ctx, mspID, diplomaID)
	if err != nil {
		return nil, err
	}
	existing, err := ctx.GetStub().GetState(key)
	if err != nil {
		return nil, internal("read diploma: %w", err)
	}
	if existing != nil {
		return nil, coded(CodeExists, "diploma already exists")
	}
	att, err := verifyIssueAttestation(ctx, mspID, diplomaID, documentHash)
	if err != nil {
		return nil, err
	}
	if err := requireHolderFree(ctx, mspID, att.holderRef); err != nil {
		return nil, err
	}
	now, txID, err := txMetadata(ctx)
	if err != nil {
		return nil, err
	}
	diploma := newActiveDiploma(mspID, diplomaID, documentHash, 1, att.digest, now, txID)
	if err := putNewDiploma(ctx, key, diploma); err != nil {
		return nil, err
	}
	if err := att.consumeChallenge(ctx, txID); err != nil {
		return nil, err
	}
	if err := putHolder(ctx, mspID, att.holderRef, diplomaID); err != nil {
		return nil, err
	}
	if err := emit(ctx, "DiplomaIssued", diplomaIssuedEvent{IssuerMSP: mspID, DiplomaID: diplomaID, Version: 1}); err != nil {
		return nil, err
	}
	return diploma, nil
}

// RevokeDiploma marks one of the caller's own active diplomas as revoked and
// frees its holder slot. The issuer is derived from the caller's identity; a
// university cannot revoke another issuer's records. The reason must come from
// the allowlist; detailed explanations stay off-chain.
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
		return nil, coded(CodeInvalidState, "diploma is %s, only ACTIVE diplomas can be revoked", diploma.Status)
	}
	holder, err := getHolderOf(ctx, mspID, diplomaID)
	if err != nil {
		return nil, err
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
	if holder != "" {
		if err := releaseHolder(ctx, mspID, holder, diplomaID); err != nil {
			return nil, err
		}
	}
	if err := emit(ctx, "DiplomaRevoked", diplomaRevokedEvent{IssuerMSP: mspID, DiplomaID: diplomaID, ReasonCode: reason}); err != nil {
		return nil, err
	}
	return diploma, nil
}

// ReplaceDiploma atomically supersedes one of the caller's active diplomas and
// creates its replacement. Both records are linked and the new one has
// version old+1. Only ACTIVE originals can be replaced; a revoked diploma needs
// a fresh issuance under the university's own approval process. The transient
// map must carry an ISSUE attestation for (newDiplomaID, newDocumentHash) whose
// holderRef equals the old record's holder, so a replacement cannot move a
// diploma to another person.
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
		return nil, coded(CodeBadArgument, "newDocumentHash must be a lowercase SHA-256 hex digest")
	}
	if oldDiplomaID == newDiplomaID {
		return nil, coded(CodeBadArgument, "replacement must use a new diplomaId")
	}
	oldKey, old, err := getDiploma(ctx, mspID, oldDiplomaID)
	if err != nil {
		return nil, err
	}
	if old.Status != StatusActive {
		return nil, coded(CodeInvalidState, "diploma is %s, only ACTIVE diplomas can be replaced", old.Status)
	}
	newKey, err := diplomaKey(ctx, mspID, newDiplomaID)
	if err != nil {
		return nil, err
	}
	existing, err := ctx.GetStub().GetState(newKey)
	if err != nil {
		return nil, internal("read diploma: %w", err)
	}
	if existing != nil {
		return nil, coded(CodeExists, "replacement diploma already exists")
	}
	oldHolder, err := getHolderOf(ctx, mspID, oldDiplomaID)
	if err != nil {
		return nil, err
	}
	if oldHolder == "" {
		return nil, coded(CodeInvalidState, "holder data for %s is not available (purged), so the holder cannot be checked; revoke it and issue a new diploma", oldDiplomaID)
	}
	if err := requireHolderMaps(ctx, mspID, oldHolder, oldDiplomaID); err != nil {
		return nil, err
	}
	att, err := verifyIssueAttestation(ctx, mspID, newDiplomaID, newDocumentHash)
	if err != nil {
		return nil, err
	}
	if att.holderRef != oldHolder {
		return nil, coded(CodeAttestationPrefix+"HOLDER_MISMATCH", "attestation holder differs from the holder of %s", oldDiplomaID)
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
	replacement := newActiveDiploma(mspID, newDiplomaID, newDocumentHash, old.Version+1, att.digest, now, txID)
	replacement.Replaces = oldDiplomaID
	replacement.ReasonCode = reason
	if err := putDiploma(ctx, oldKey, old); err != nil {
		return nil, err
	}
	if err := putNewDiploma(ctx, newKey, replacement); err != nil {
		return nil, err
	}
	if err := att.consumeChallenge(ctx, txID); err != nil {
		return nil, err
	}
	if err := putHolder(ctx, mspID, oldHolder, newDiplomaID); err != nil {
		return nil, err
	}
	if err := emit(ctx, "DiplomaReplaced", diplomaReplacedEvent{IssuerMSP: mspID, OldID: oldDiplomaID, NewID: newDiplomaID, Version: replacement.Version}); err != nil {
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
// attestation. An unknown record returns found=false rather than an error;
// malformed input returns an error.
func (s *SmartContract) VerifyDiploma(ctx contractapi.TransactionContextInterface, issuerMSP, diplomaID, candidateHash string) (*RegistryVerification, error) {
	if !hashPattern.MatchString(candidateHash) {
		return nil, coded(CodeBadArgument, "candidateHash must be a lowercase SHA-256 hex digest")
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
	result.Version = diploma.Version
	return result, nil
}

// GetDiplomaHistory returns every committed modification of one diploma record,
// oldest first. It uses Fabric's key history, which the peer must have enabled
// (the default). Run it as an evaluate, not as a submitted transaction.
func (s *SmartContract) GetDiplomaHistory(ctx contractapi.TransactionContextInterface, issuerMSP, diplomaID string) ([]*HistoryEntry, error) {
	key, err := diplomaKey(ctx, issuerMSP, diplomaID)
	if err != nil {
		return nil, err
	}
	iter, err := ctx.GetStub().GetHistoryForKey(key)
	if err != nil {
		return nil, internal("read history: %w", err)
	}
	defer iter.Close()
	entries := []*HistoryEntry{}
	for iter.HasNext() {
		mod, err := iter.Next()
		if err != nil {
			return nil, internal("read history: %w", err)
		}
		entry := &HistoryEntry{TxID: mod.TxId, IsDelete: mod.IsDelete}
		if mod.Timestamp != nil {
			entry.Timestamp = mod.Timestamp.AsTime().UTC().Format(time.RFC3339Nano)
		}
		if !mod.IsDelete {
			var d Diploma
			if err := json.Unmarshal(mod.Value, &d); err != nil {
				return nil, internal("decode historic diploma: %w", err)
			}
			entry.Status, entry.Version = string(d.Status), d.Version
		}
		entries = append(entries, entry)
	}
	if len(entries) == 0 {
		return nil, errDiplomaNotFound
	}
	return entries, nil
}

func diplomaKey(ctx contractapi.TransactionContextInterface, issuerMSP, diplomaID string) (string, error) {
	if !idPattern.MatchString(issuerMSP) || !idPattern.MatchString(diplomaID) {
		return "", coded(CodeBadArgument, "issuerMSP and diplomaId must contain 1-128 ASCII letters, digits, underscores, or hyphens")
	}
	key, err := ctx.GetStub().CreateCompositeKey("diploma", []string{issuerMSP, diplomaID})
	if err != nil {
		return "", internal("create diploma key: %w", err)
	}
	return key, nil
}

// requireRole returns the caller's MSP ID after checking its role attribute.
func requireRole(ctx contractapi.TransactionContextInterface, role string) (string, error) {
	mspID, err := ctx.GetClientIdentity().GetMSPID()
	if err != nil {
		return "", internal("read caller MSP: %w", err)
	}
	if err := ctx.GetClientIdentity().AssertAttributeValue("role", role); err != nil {
		return "", coded(CodeUnauthorized, "operation requires role=%s", role)
	}
	return mspID, nil
}

func parseReasonCode(value string) (ReasonCode, error) {
	switch reason := ReasonCode(value); reason {
	case ReasonAdminError, ReasonFraudConfirmed, ReasonDocumentReissued:
		return reason, nil
	default:
		return "", coded(CodeBadArgument, "unknown reasonCode %q", value)
	}
}

// txTime returns the transaction timestamp. It is proposal metadata supplied by
// the client and endorsed identically by every endorser, which is what makes it
// usable as a deterministic clock. It is not a trusted time source: a client can
// pick any timestamp, which is why attestations are also single-use.
func txTime(ctx contractapi.TransactionContextInterface) (time.Time, error) {
	timestamp, err := ctx.GetStub().GetTxTimestamp()
	if err != nil {
		return time.Time{}, internal("read transaction timestamp: %w", err)
	}
	if timestamp == nil {
		return time.Time{}, internal("transaction timestamp is missing")
	}
	if err := timestamp.CheckValid(); err != nil {
		return time.Time{}, internal("invalid transaction timestamp: %w", err)
	}
	return timestamp.AsTime().UTC(), nil
}

// txMetadata returns the transaction timestamp in UTC RFC3339 and the
// transaction ID.
func txMetadata(ctx contractapi.TransactionContextInterface) (string, string, error) {
	t, err := txTime(ctx)
	if err != nil {
		return "", "", err
	}
	return t.Format(time.RFC3339Nano), ctx.GetStub().GetTxID(), nil
}

func newActiveDiploma(issuerMSP, diplomaID, documentHash string, version int, attestationDigest, now, txID string) *Diploma {
	return &Diploma{
		SchemaVersion: SchemaVersion,
		DiplomaID:     diplomaID, IssuerMSP: issuerMSP, DocumentHash: documentHash,
		Version: version, AttestationDigest: attestationDigest,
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
		return "", nil, internal("read diploma: %w", err)
	}
	if data == nil {
		return "", nil, errDiplomaNotFound
	}
	var diploma Diploma
	if err := json.Unmarshal(data, &diploma); err != nil {
		return "", nil, internal("decode diploma: %w", err)
	}
	return key, &diploma, nil
}

func putDiploma(ctx contractapi.TransactionContextInterface, key string, diploma *Diploma) error {
	data, err := json.Marshal(diploma)
	if err != nil {
		return internal("encode diploma: %w", err)
	}
	if err := ctx.GetStub().PutState(key, data); err != nil {
		return internal("write diploma: %w", err)
	}
	return nil
}

// putNewDiploma writes a freshly created diploma and pins its state-based
// endorsement policy to AND(issuer peer, Regulator peer). The policy applies to
// every later write of the key (revoke, replace).
func putNewDiploma(ctx contractapi.TransactionContextInterface, key string, diploma *Diploma) error {
	if err := putDiploma(ctx, key, diploma); err != nil {
		return err
	}
	ep, err := statebased.NewStateEP(nil)
	if err != nil {
		return internal("build endorsement policy: %w", err)
	}
	if err := ep.AddOrgs(statebased.RoleTypePeer, diploma.IssuerMSP, RegulatorMSP); err != nil {
		return internal("build endorsement policy: %w", err)
	}
	policy, err := ep.Policy()
	if err != nil {
		return internal("build endorsement policy: %w", err)
	}
	if err := ctx.GetStub().SetStateValidationParameter(key, policy); err != nil {
		return internal("set endorsement policy: %w", err)
	}
	return nil
}
