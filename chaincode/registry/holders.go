package registry

import (
	"errors"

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
		ref, err := getHolderOf(ctx, issuerMSP, diplomaID)
		if err != nil {
			return err
		}
		coll := holdersCollection(issuerMSP)
		if ref != "" {
			mapped, err := ctx.GetStub().GetPrivateData(coll, holderKey(ref))
			if err != nil {
				return internal("read holder collection: %w", err)
			}
			if string(mapped) == diplomaID {
				if err := ctx.GetStub().PurgePrivateData(coll, holderKey(ref)); err != nil {
					return internal("purge holder entry: %w", err)
				}
			}
			if err := ctx.GetStub().PurgePrivateData(coll, byDiplomaKey(diplomaID)); err != nil {
				return internal("purge holder entry: %w", err)
			}
		}
	}
	if !found {
		return errDiplomaNotFound
	}
	return nil
}
