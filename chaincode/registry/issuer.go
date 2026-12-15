package registry

import (
	"encoding/json"
	"fmt"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// RegisterIssuer adds an issuer organization. Only AuthorityMSP identities with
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
		return nil, fmt.Errorf("read issuer: %w", err)
	}
	if existing != nil {
		return nil, fmt.Errorf("issuer already registered")
	}
	now, _, err := txMetadata(ctx)
	if err != nil {
		return nil, err
	}
	issuer := &Issuer{MSPID: mspID, Enabled: true, RegisteredAt: now, UpdatedAt: now}
	if err := putIssuer(ctx, key, issuer); err != nil {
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
	if mspID != AuthorityMSP {
		return fmt.Errorf("issuer governance requires %s membership", AuthorityMSP)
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
		return "", fmt.Errorf("caller organization is not a registered issuer: %w", err)
	}
	if !issuer.Enabled {
		return "", fmt.Errorf("issuer %s is disabled", mspID)
	}
	return mspID, nil
}

func issuerKey(ctx contractapi.TransactionContextInterface, mspID string) (string, error) {
	if !idPattern.MatchString(mspID) {
		return "", fmt.Errorf("mspId must contain 1–128 ASCII letters, digits, underscores, or hyphens")
	}
	key, err := ctx.GetStub().CreateCompositeKey("issuer", []string{mspID})
	if err != nil {
		return "", fmt.Errorf("create issuer key: %w", err)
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
		return "", nil, fmt.Errorf("read issuer: %w", err)
	}
	if data == nil {
		return "", nil, fmt.Errorf("issuer not found")
	}
	var issuer Issuer
	if err := json.Unmarshal(data, &issuer); err != nil {
		return "", nil, fmt.Errorf("decode issuer: %w", err)
	}
	return key, &issuer, nil
}

func putIssuer(ctx contractapi.TransactionContextInterface, key string, issuer *Issuer) error {
	data, err := json.Marshal(issuer)
	if err != nil {
		return fmt.Errorf("encode issuer: %w", err)
	}
	if err := ctx.GetStub().PutState(key, data); err != nil {
		return fmt.Errorf("write issuer: %w", err)
	}
	return nil
}
