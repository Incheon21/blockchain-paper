package registry

import (
	"errors"
	"sort"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// Holder pseudonyms live only in per-issuer private data collections
// holders_<issuerMSP> (members: that issuer and the Regulator):
//
//	holder~<holderRef>    -> active diplomaId   (uniqueness: one ACTIVE diploma per holder)
//	byDiploma~<diplomaId> -> holderRef          (kept after revoke, for replace and erasure)
//
// Nothing here is written to public state or to events. Private data is shared
// with collection members and only its hashes go to non-members' ledgers, so a
// holderRef is still personal data in the GDPR/PDP sense: it is a pseudonym of
// the NIM, keyed by an oracle secret.

func holdersCollection(issuerMSP string) string { return "holders_" + issuerMSP }

func holderKey(holderRef string) string    { return "holder~" + holderRef }
func byDiplomaKey(diplomaID string) string { return "byDiploma~" + diplomaID }

// requireHolderFree rejects issuance when the holder already owns an ACTIVE
// diploma at this issuer. A holder entry pointing at a diploma that is no longer
// ACTIVE (which the revoke and replace paths do not produce) does not block.
func requireHolderFree(ctx contractapi.TransactionContextInterface, issuerMSP, holderRef string) error {
	mapped, err := ctx.GetStub().GetPrivateData(holdersCollection(issuerMSP), holderKey(holderRef))
	if err != nil {
		return internal("read holder collection: %w", err)
	}
	if mapped == nil {
		return nil
	}
	switch _, d, err := getDiploma(ctx, issuerMSP, string(mapped)); {
	case err == nil && d.Status == StatusActive:
		return coded(CodeHolderHasActive, "the holder already has an ACTIVE diploma (%s); revoke or replace it first", d.DiplomaID)
	case err != nil && !errors.Is(err, errDiplomaNotFound):
		return err
	}
	return nil
}

// requireHolderMaps checks that holder~<ref> points at the given diploma.
func requireHolderMaps(ctx contractapi.TransactionContextInterface, issuerMSP, holderRef, diplomaID string) error {
	mapped, err := ctx.GetStub().GetPrivateData(holdersCollection(issuerMSP), holderKey(holderRef))
	if err != nil {
		return internal("read holder collection: %w", err)
	}
	if string(mapped) != diplomaID {
		return coded(CodeInvalidState, "holder slot does not point at %s", diplomaID)
	}
	return nil
}

// getHolderOf returns the holderRef recorded for a diploma, or "" when the
// entry is absent (never created or purged).
func getHolderOf(ctx contractapi.TransactionContextInterface, issuerMSP, diplomaID string) (string, error) {
	ref, err := ctx.GetStub().GetPrivateData(holdersCollection(issuerMSP), byDiplomaKey(diplomaID))
	if err != nil {
		return "", internal("read holder collection: %w", err)
	}
	return string(ref), nil
}

// putHolder points the holder slot at diplomaID and records the reverse entry.
func putHolder(ctx contractapi.TransactionContextInterface, issuerMSP, holderRef, diplomaID string) error {
	coll := holdersCollection(issuerMSP)
	if err := ctx.GetStub().PutPrivateData(coll, holderKey(holderRef), []byte(diplomaID)); err != nil {
		return internal("write holder collection: %w", err)
	}
	if err := ctx.GetStub().PutPrivateData(coll, byDiplomaKey(diplomaID), []byte(holderRef)); err != nil {
		return internal("write holder collection: %w", err)
	}
	return nil
}

// releaseHolder frees the holder slot if it still points at diplomaID. The
// byDiploma~ entry stays.
func releaseHolder(ctx contractapi.TransactionContextInterface, issuerMSP, holderRef, diplomaID string) error {
	coll := holdersCollection(issuerMSP)
	mapped, err := ctx.GetStub().GetPrivateData(coll, holderKey(holderRef))
	if err != nil {
		return internal("read holder collection: %w", err)
	}
	if string(mapped) != diplomaID {
		return nil
	}
	if err := ctx.GetStub().DelPrivateData(coll, holderKey(holderRef)); err != nil {
		return internal("delete holder entry: %w", err)
	}
	return nil
}

// PurgeHolder erases the holder pseudonym entries tied to a diploma (right to
// erasure) with PurgePrivateData, which removes the values from the peers'
// private state rather than just marking them deleted. The diploma record on the
// public ledger is untouched; it holds no personal data.
//
// Callers: a RegulatorMSP governanceAdmin (any issuer) or an issuerAdmin of the
// diploma's own issuer. The Regulator does not name an issuer, so the purge is
// applied to every registered issuer that has a record with this diplomaId.
// Opaque IDs make a collision between issuers negligible.
//
// Replacement chains: a replaced diploma keeps its own byDiploma~ entry, so the
// purge follows the public replaces / replacedBy links in both directions
// (at most 1000 hops each way) and erases the byDiploma~ entry of every diploma
// in the chain plus the holder~ slot they point through. Purging any member of a
// chain therefore erases the whole chain's holder data.
//
// After a purge: the holder can be issued a new diploma even while this one is
// ACTIVE (the uniqueness slot is gone), and this diploma can no longer be
// replaced, because its holder cannot be checked. Purging is idempotent. Purged
// values may still exist in the hashes of historic blocks and in backups of
// peers that were collection members; see the README.
func (s *SmartContract) PurgeHolder(ctx contractapi.TransactionContextInterface, diplomaID string) error {
	if !idPattern.MatchString(diplomaID) {
		return coded(CodeBadArgument, "diplomaId must contain 1-128 ASCII letters, digits, underscores, or hyphens")
	}
	var issuers []string
	if mspID, err := requireRole(ctx, RoleGovernanceAdmin); err == nil && mspID == RegulatorMSP {
		list, err := listIssuerIDs(ctx)
		if err != nil {
			return err
		}
		issuers = list
	} else if mspID, err := requireRole(ctx, RoleIssuerAdmin); err == nil {
		issuers = []string{mspID}
	} else {
		return coded(CodeUnauthorized, "PurgeHolder requires a %s governanceAdmin or an issuerAdmin of the diploma's issuer", RegulatorMSP)
	}
	found := false
	for _, issuerMSP := range issuers {
		if _, _, err := getDiploma(ctx, issuerMSP, diplomaID); err != nil {
			if errors.Is(err, errDiplomaNotFound) {
				continue
			}
			return err
		}
		found = true
		if err := purgeHolderChain(ctx, issuerMSP, diplomaID); err != nil {
			return err
		}
	}
	if !found {
		return errDiplomaNotFound
	}
	return nil
}

// maxChainHops bounds each direction of the replacement-chain walk.
const maxChainHops = 1000

// replacementChain returns every diploma linked to diplomaID through the public
// replaces / replacedBy fields, in a deterministic order: oldest ancestor first,
// ending with the newest descendant. The walk is bounded and loop-safe.
func replacementChain(ctx contractapi.TransactionContextInterface, issuerMSP, diplomaID string) ([]string, error) {
	seen := map[string]bool{diplomaID: true}
	_, start, err := getDiploma(ctx, issuerMSP, diplomaID)
	if err != nil {
		return nil, err
	}
	var back []string // ancestors, nearest first
	for cur, hops := start, 0; cur.Replaces != "" && hops < maxChainHops; hops++ {
		if seen[cur.Replaces] {
			break
		}
		_, prev, err := getDiploma(ctx, issuerMSP, cur.Replaces)
		if errors.Is(err, errDiplomaNotFound) {
			break
		} else if err != nil {
			return nil, err
		}
		seen[cur.Replaces] = true
		back = append(back, cur.Replaces)
		cur = prev
	}
	var fwd []string // descendants, nearest first
	for cur, hops := start, 0; cur.ReplacedBy != "" && hops < maxChainHops; hops++ {
		if seen[cur.ReplacedBy] {
			break
		}
		_, next, err := getDiploma(ctx, issuerMSP, cur.ReplacedBy)
		if errors.Is(err, errDiplomaNotFound) {
			break
		} else if err != nil {
			return nil, err
		}
		seen[cur.ReplacedBy] = true
		fwd = append(fwd, cur.ReplacedBy)
		cur = next
	}
	chain := make([]string, 0, len(back)+1+len(fwd))
	for i := len(back) - 1; i >= 0; i-- {
		chain = append(chain, back[i])
	}
	chain = append(chain, diplomaID)
	return append(chain, fwd...), nil
}

// purgeHolderChain erases every holder-derived private entry of the diploma and
// of all diplomas linked to it by replacement: each byDiploma~<id> entry and the
// holder~<ref> slot of every ref found, provided the slot points into the chain.
// All reads happen before any purge (Fabric reads committed state only).
func purgeHolderChain(ctx contractapi.TransactionContextInterface, issuerMSP, diplomaID string) error {
	chain, err := replacementChain(ctx, issuerMSP, diplomaID)
	if err != nil {
		return err
	}
	inChain := make(map[string]bool, len(chain))
	for _, id := range chain {
		inChain[id] = true
	}
	coll := holdersCollection(issuerMSP)
	var keys []string // purge order: byDiploma~ entries in chain order, then holder~ slots sorted
	refs := map[string]bool{}
	for _, id := range chain {
		ref, err := getHolderOf(ctx, issuerMSP, id)
		if err != nil {
			return err
		}
		if ref == "" {
			continue
		}
		keys = append(keys, byDiplomaKey(id))
		refs[ref] = true
	}
	sortedRefs := make([]string, 0, len(refs))
	for ref := range refs {
		sortedRefs = append(sortedRefs, ref)
	}
	sort.Strings(sortedRefs)
	for _, ref := range sortedRefs {
		mapped, err := ctx.GetStub().GetPrivateData(coll, holderKey(ref))
		if err != nil {
			return internal("read holder collection: %w", err)
		}
		if mapped != nil && inChain[string(mapped)] {
			keys = append(keys, holderKey(ref))
		}
	}
	for _, key := range keys {
		if err := ctx.GetStub().PurgePrivateData(coll, key); err != nil {
			return internal("purge holder entry: %w", err)
		}
	}
	return nil
}
