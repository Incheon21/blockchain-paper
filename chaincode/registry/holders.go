package registry

import (
	"errors"
	"sort"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// pseudonim pemegang cuma ada di private data holders_<issuerMSP>, anggotanya penerbit itu sama
// regulator:
//
// 	holder~<holderRef>    -> diplomaId aktif   (satu orang satu ijazah aktif)
// 	byDiploma~<diplomaId> -> holderRef         (tetep ada abis dicabut, buat ganti sama hapus data)
//
// ga ada yang ditulis ke state publik atau event. holderRef tetep dihitung data pribadi soalnya
// turunan dari nim.

func holdersCollection(issuerMSP string) string { return "holders_" + issuerMSP }

func holderKey(holderRef string) string    { return "holder~" + holderRef }
func byDiplomaKey(diplomaID string) string { return "byDiploma~" + diplomaID }

// tolak kalo orangnya masih punya ijazah aktif di penerbit ini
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

// "" kalo ga ada (belum pernah dibikin atau udah dihapus)
func getHolderOf(ctx contractapi.TransactionContextInterface, issuerMSP, diplomaID string) (string, error) {
	ref, err := ctx.GetStub().GetPrivateData(holdersCollection(issuerMSP), byDiplomaKey(diplomaID))
	if err != nil {
		return "", internal("read holder collection: %w", err)
	}
	return string(ref), nil
}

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

// kosongin slot kalo masih nunjuk ke ijazah ini, entri byDiploma~ dibiarin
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

// hapus pseudonim pemegang dari private data pake PurgePrivateData. record ijazah di ledger publik
// ga diubah.
//
// yang boleh: governanceAdmin regulator, atau issuerAdmin penerbitnya. ijazah yang pernah diganti
// ikut kehapus satu rantai.
//
// abis dihapus, orangnya bisa dapet ijazah baru, tapi ijazah yang ini ga bisa diganti lagi. hash
// di blok lama sama backup peer tetep ada. aman diulang.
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

// batas langkah ke tiap arah biar ga muter terus
const maxChainHops = 1000

// semua ijazah yang nyambung lewat replaces / replacedBy, dari yang paling lama ke paling baru
func replacementChain(ctx contractapi.TransactionContextInterface, issuerMSP, diplomaID string) ([]string, error) {
	seen := map[string]bool{diplomaID: true}
	_, start, err := getDiploma(ctx, issuerMSP, diplomaID)
	if err != nil {
		return nil, err
	}
	var back []string // yang lama, dari paling deket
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
	var fwd []string // yang baru, dari paling deket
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

// hapus semua entri pemegang satu rantai. semua dibaca dulu baru dihapus, soalnya fabric cuma baca
// state yang udah commit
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
	var keys []string // urutan hapus: byDiploma~ sesuai rantai, terus holder~ diurutin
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
