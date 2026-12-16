package registry

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// AnchorAuditLog appends a commitment to the off-chain verification audit log:
// the hash-chain head and the number of entries it covers. Records are
// append-only and numbered from 1; this contract has no function that edits or
// deletes one. Only RegulatorMSP governanceAdmin may anchor. The chaincode does
// not check that headHash matches any log (it cannot see the log); an auditor
// compares the anchor with the log they are given.
func (s *SmartContract) AnchorAuditLog(ctx contractapi.TransactionContextInterface, headHash string, count int) (*AuditAnchor, error) {
	if err := requireGovernance(ctx); err != nil {
		return nil, err
	}
	if !hashPattern.MatchString(headHash) {
		return nil, coded(CodeBadArgument, "headHash must be a lowercase SHA-256 hex digest")
	}
	if count < 0 {
		return nil, coded(CodeBadArgument, "count must not be negative")
	}
	counterKey, err := ctx.GetStub().CreateCompositeKey("anchorseq", nil)
	if err != nil {
		return nil, internal("create anchor counter key: %w", err)
	}
	raw, err := ctx.GetStub().GetState(counterKey)
	if err != nil {
		return nil, internal("read anchor counter: %w", err)
	}
	last := 0
	if raw != nil {
		if last, err = strconv.Atoi(string(raw)); err != nil {
			return nil, internal("decode anchor counter: %w", err)
		}
	}
	seq := last + 1
	now, txID, err := txMetadata(ctx)
	if err != nil {
		return nil, err
	}
	anchor := &AuditAnchor{Seq: seq, HeadHash: headHash, Count: count, AnchoredAt: now, TxID: txID}
	data, err := json.Marshal(anchor)
	if err != nil {
		return nil, internal("encode anchor: %w", err)
	}
	key, err := ctx.GetStub().CreateCompositeKey("anchor", []string{fmt.Sprintf("%010d", seq)})
	if err != nil {
		return nil, internal("create anchor key: %w", err)
	}
	if err := ctx.GetStub().PutState(key, data); err != nil {
		return nil, internal("write anchor: %w", err)
	}
	if err := ctx.GetStub().PutState(counterKey, []byte(strconv.Itoa(seq))); err != nil {
		return nil, internal("write anchor counter: %w", err)
	}
	if err := emit(ctx, "AuditAnchored", auditAnchoredEvent{Seq: seq, HeadHash: headHash, Count: count}); err != nil {
		return nil, err
	}
	return anchor, nil
}

// ReadAuditAnchors lists all anchors in sequence order.
func (s *SmartContract) ReadAuditAnchors(ctx contractapi.TransactionContextInterface) ([]*AuditAnchor, error) {
	iter, err := ctx.GetStub().GetStateByPartialCompositeKey("anchor", nil)
	if err != nil {
		return nil, internal("list anchors: %w", err)
	}
	defer iter.Close()
	anchors := []*AuditAnchor{}
	for iter.HasNext() {
		kv, err := iter.Next()
		if err != nil {
			return nil, internal("list anchors: %w", err)
		}
		var a AuditAnchor
		if err := json.Unmarshal(kv.Value, &a); err != nil {
			return nil, internal("decode anchor: %w", err)
		}
		anchors = append(anchors, &a)
	}
	return anchors, nil
}
