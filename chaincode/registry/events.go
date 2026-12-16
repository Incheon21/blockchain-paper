package registry

import (
	"encoding/json"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// Event payloads. None contains personal data, holder pseudonyms or attestation
// content. Fabric delivers at most one event per transaction, so every
// transaction emits exactly the one event that describes it (a replacement emits
// only DiplomaReplaced).
type (
	issuerChangedEvent struct {
		MSPID   string `json:"mspId"`
		Enabled bool   `json:"enabled"`
	}
	oracleKeyChangedEvent struct {
		IssuerMSP string `json:"issuerMSP"`
		KeyID     string `json:"keyId"`
		Revoked   bool   `json:"revoked"`
	}
	diplomaIssuedEvent struct {
		IssuerMSP string `json:"issuerMSP"`
		DiplomaID string `json:"diplomaId"`
		Version   int    `json:"version"`
	}
	diplomaRevokedEvent struct {
		IssuerMSP  string     `json:"issuerMSP"`
		DiplomaID  string     `json:"diplomaId"`
		ReasonCode ReasonCode `json:"reasonCode"`
	}
	diplomaReplacedEvent struct {
		IssuerMSP string `json:"issuerMSP"`
		OldID     string `json:"oldId"`
		NewID     string `json:"newId"`
		Version   int    `json:"version"`
	}
	auditAnchoredEvent struct {
		Seq      int    `json:"seq"`
		HeadHash string `json:"headHash"`
		Count    int    `json:"count"`
	}
)

func emit(ctx contractapi.TransactionContextInterface, name string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return internal("encode event %s: %w", name, err)
	}
	if err := ctx.GetStub().SetEvent(name, data); err != nil {
		return internal("set event %s: %w", name, err)
	}
	return nil
}
