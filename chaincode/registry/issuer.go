package registry

import (
	"encoding/json"
	"errors"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// RegisterIssuer adds an issuer organization. Only RegulatorMSP identities with
// role=governanceAdmin may call it. Registration is create-only; a new issuer
// starts enabled, and later changes go through SetIssuerEnabled.
func (s *SmartContract) RegisterIssuer(ctx contractapi.TransactionContextInterface, mspID string) (*Issuer, error) {
	if err := requireGovernance(ctx); err != nil {
		return nil, err
	}
	key, err := issuerKey(ctx, mspID)
	if err != nil {
		return nil, err
	}
	existing, err := ctx.GetStub().GetState(key)
	if err != nil {
		return nil, internal("read issuer: %w", err)
	}
	if existing != nil {
		return nil, coded(CodeExists, "issuer already registered")
	}
	now, _, err := txMetadata(ctx)
	if err != nil {
		return nil, err
	}
	issuer := &Issuer{MSPID: mspID, Enabled: true, RegisteredAt: now, UpdatedAt: now}
	if err := putIssuer(ctx, key, issuer); err != nil {
		return nil, err
	}
	if err := emit(ctx, "IssuerChanged", issuerChangedEvent{MSPID: mspID, Enabled: true}); err != nil {
		return nil, err
	}
	return issuer, nil
}

// SetIssuerEnabled enables or disables an issuer's authority to issue new
// diplomas. It does not touch diplomas already issued: their status is a
// separate fact recorded on each diploma.
func (s *SmartContract) SetIssuerEnabled(ctx contractapi.TransactionContextInterface, mspID string, enabled bool) (*Issuer, error) {
	if err := requireGovernance(ctx); err != nil {
		return nil, err
	}
	key, issuer, err := getIssuer(ctx, mspID)
	if err != nil {
		return nil, err
	}
	now, _, err := txMetadata(ctx)
	if err != nil {
		return nil, err
	}
	issuer.Enabled = enabled
	issuer.UpdatedAt = now
	if err := putIssuer(ctx, key, issuer); err != nil {
		return nil, err
	}
	if err := emit(ctx, "IssuerChanged", issuerChangedEvent{MSPID: mspID, Enabled: enabled}); err != nil {
		return nil, err
	}
	return issuer, nil
}

// ReadIssuer returns an issuer record, or an error if it is not registered.
func (s *SmartContract) ReadIssuer(ctx contractapi.TransactionContextInterface, mspID string) (*Issuer, error) {
	_, issuer, err := getIssuer(ctx, mspID)
	return issuer, err
}

func requireGovernance(ctx contractapi.TransactionContextInterface) error {
	mspID, err := requireRole(ctx, RoleGovernanceAdmin)
	if err != nil {
		return err
	}
	if mspID != RegulatorMSP {
		return coded(CodeUnauthorized, "governance requires %s membership", RegulatorMSP)
	}
	return nil
}

// requireEnabledIssuer checks the caller's role and that its organization is a
// registered, enabled issuer. The issuer record is read through the stub, so on
// a real network a concurrent disable should either order before or conflict
// with the issuance at validation time; that is not exercised by unit tests.
func requireEnabledIssuer(ctx contractapi.TransactionContextInterface, role string) (string, error) {
	mspID, err := requireRole(ctx, role)
	if err != nil {
		return "", err
	}
	_, issuer, err := getIssuer(ctx, mspID)
	if err != nil {
		if errors.Is(err, errIssuerNotFound) {
			return "", coded(CodeIssuerUnknown, "caller organization %s is not a registered issuer", mspID)
		}
		return "", err
	}
	if !issuer.Enabled {
		return "", coded(CodeIssuerDisabled, "issuer %s is disabled", mspID)
	}
	return mspID, nil
}

func issuerKey(ctx contractapi.TransactionContextInterface, mspID string) (string, error) {
	if !idPattern.MatchString(mspID) {
		return "", coded(CodeBadArgument, "mspId must contain 1-128 ASCII letters, digits, underscores, or hyphens")
	}
	key, err := ctx.GetStub().CreateCompositeKey("issuer", []string{mspID})
	if err != nil {
		return "", internal("create issuer key: %w", err)
	}
	return key, nil
}

func getIssuer(ctx contractapi.TransactionContextInterface, mspID string) (string, *Issuer, error) {
	key, err := issuerKey(ctx, mspID)
	if err != nil {
		return "", nil, err
	}
	data, err := ctx.GetStub().GetState(key)
	if err != nil {
		return "", nil, internal("read issuer: %w", err)
	}
	if data == nil {
		return "", nil, errIssuerNotFound
	}
	var issuer Issuer
	if err := json.Unmarshal(data, &issuer); err != nil {
		return "", nil, internal("decode issuer: %w", err)
	}
	return key, &issuer, nil
}

func putIssuer(ctx contractapi.TransactionContextInterface, key string, issuer *Issuer) error {
	data, err := json.Marshal(issuer)
	if err != nil {
		return internal("encode issuer: %w", err)
	}
	if err := ctx.GetStub().PutState(key, data); err != nil {
		return internal("write issuer: %w", err)
	}
	return nil
}

// listIssuerIDs returns the registered issuer MSP IDs in key order.
func listIssuerIDs(ctx contractapi.TransactionContextInterface) ([]string, error) {
	iter, err := ctx.GetStub().GetStateByPartialCompositeKey("issuer", nil)
	if err != nil {
		return nil, internal("list issuers: %w", err)
	}
	defer iter.Close()
	var ids []string
	for iter.HasNext() {
		kv, err := iter.Next()
		if err != nil {
			return nil, internal("list issuers: %w", err)
		}
		var issuer Issuer
		if err := json.Unmarshal(kv.Value, &issuer); err != nil {
			return nil, internal("decode issuer: %w", err)
		}
		ids = append(ids, issuer.MSPID)
	}
	return ids, nil
}
