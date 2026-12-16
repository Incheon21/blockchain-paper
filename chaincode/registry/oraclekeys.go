package registry

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// RegisterOracleKey registers an Ed25519 public key for an issuer's academic
// oracle. Only RegulatorMSP governanceAdmin may call it, the issuer must
// already be registered, and key IDs are unique per issuer. Registering the key
// is what makes attestations signed with it acceptable to every endorser.
func (s *SmartContract) RegisterOracleKey(ctx contractapi.TransactionContextInterface, issuerMSP, keyID, publicKeyB64 string) (*OracleKey, error) {
	if err := requireGovernance(ctx); err != nil {
		return nil, err
	}
	if _, _, err := getIssuer(ctx, issuerMSP); err != nil {
		return nil, err
	}
	key, err := oracleKeyKey(ctx, issuerMSP, keyID)
	if err != nil {
		return nil, err
	}
	pub, err := base64.StdEncoding.DecodeString(publicKeyB64)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, coded(CodeBadArgument, "publicKeyB64 must be the standard base64 encoding of a 32-byte Ed25519 public key")
	}
	existing, err := ctx.GetStub().GetState(key)
	if err != nil {
		return nil, internal("read oracle key: %w", err)
	}
	if existing != nil {
		return nil, coded(CodeExists, "oracle key %s already registered for %s", keyID, issuerMSP)
	}
	now, _, err := txMetadata(ctx)
	if err != nil {
		return nil, err
	}
	k := &OracleKey{IssuerMSP: issuerMSP, KeyID: keyID, PublicKey: base64.StdEncoding.EncodeToString(pub), RegisteredAt: now}
	if err := putOracleKey(ctx, key, k); err != nil {
		return nil, err
	}
	if err := emit(ctx, "OracleKeyChanged", oracleKeyChangedEvent{IssuerMSP: issuerMSP, KeyID: keyID, Revoked: false}); err != nil {
		return nil, err
	}
	return k, nil
}

// RevokeOracleKey stamps the key with the transaction time. A revoked key never
// verifies again, including attestations it signed earlier. Revoking twice is an
// invalid-state error.
func (s *SmartContract) RevokeOracleKey(ctx contractapi.TransactionContextInterface, issuerMSP, keyID string) (*OracleKey, error) {
	if err := requireGovernance(ctx); err != nil {
		return nil, err
	}
	key, err := oracleKeyKey(ctx, issuerMSP, keyID)
	if err != nil {
		return nil, err
	}
	k, err := getOracleKey(ctx, key)
	if err != nil {
		return nil, err
	}
	if k.RevokedAt != "" {
		return nil, coded(CodeInvalidState, "oracle key %s is already revoked", keyID)
	}
	now, _, err := txMetadata(ctx)
	if err != nil {
		return nil, err
	}
	k.RevokedAt = now
	if err := putOracleKey(ctx, key, k); err != nil {
		return nil, err
	}
	if err := emit(ctx, "OracleKeyChanged", oracleKeyChangedEvent{IssuerMSP: issuerMSP, KeyID: keyID, Revoked: true}); err != nil {
		return nil, err
	}
	return k, nil
}

// ReadOracleKeys lists every key registered for an issuer, revoked ones
// included (with revokedAt set), ordered by key ID. Verifiers must skip revoked
// keys.
func (s *SmartContract) ReadOracleKeys(ctx contractapi.TransactionContextInterface, issuerMSP string) ([]*OracleKey, error) {
	if !idPattern.MatchString(issuerMSP) {
		return nil, coded(CodeBadArgument, "issuerMSP must contain 1-128 ASCII letters, digits, underscores, or hyphens")
	}
	return listOracleKeys(ctx, issuerMSP)
}

func listOracleKeys(ctx contractapi.TransactionContextInterface, issuerMSP string) ([]*OracleKey, error) {
	iter, err := ctx.GetStub().GetStateByPartialCompositeKey("oraclekey", []string{issuerMSP})
	if err != nil {
		return nil, internal("list oracle keys: %w", err)
	}
	defer iter.Close()
	keys := []*OracleKey{}
	for iter.HasNext() {
		kv, err := iter.Next()
		if err != nil {
			return nil, internal("list oracle keys: %w", err)
		}
		var k OracleKey
		if err := json.Unmarshal(kv.Value, &k); err != nil {
			return nil, internal("decode oracle key: %w", err)
		}
		keys = append(keys, &k)
	}
	return keys, nil
}

func oracleKeyKey(ctx contractapi.TransactionContextInterface, issuerMSP, keyID string) (string, error) {
	if !idPattern.MatchString(issuerMSP) || !idPattern.MatchString(keyID) {
		return "", coded(CodeBadArgument, "issuerMSP and keyId must contain 1-128 ASCII letters, digits, underscores, or hyphens")
	}
	key, err := ctx.GetStub().CreateCompositeKey("oraclekey", []string{issuerMSP, keyID})
	if err != nil {
		return "", internal("create oracle key key: %w", err)
	}
	return key, nil
}

func getOracleKey(ctx contractapi.TransactionContextInterface, key string) (*OracleKey, error) {
	data, err := ctx.GetStub().GetState(key)
	if err != nil {
		return nil, internal("read oracle key: %w", err)
	}
	if data == nil {
		return nil, errKeyNotFound
	}
	var k OracleKey
	if err := json.Unmarshal(data, &k); err != nil {
		return nil, internal("decode oracle key: %w", err)
	}
	return &k, nil
}

func putOracleKey(ctx contractapi.TransactionContextInterface, key string, k *OracleKey) error {
	data, err := json.Marshal(k)
	if err != nil {
		return internal("encode oracle key: %w", err)
	}
	if err := ctx.GetStub().PutState(key, data); err != nil {
		return internal("write oracle key: %w", err)
	}
	return nil
}
