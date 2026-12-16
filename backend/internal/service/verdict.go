package service

import (
	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/Incheon21/blockchain-paper/backend/internal/model"
)

// MapVerdict implements decision D5 exactly as documented on the VerifyResult
// schema in contracts/backend.openapi.yaml, evaluated in this order:
//
//	NOT_FOUND     if the ledger has no record
//	REVOKED       if the registry status is REVOKED
//	SUPERSEDED    if the registry status is SUPERSEDED
//	INVALID       if the presented hash differs, or the academic status is
//	              NOT_GRADUATED or NO_RECORD (from VALID evidence only)
//	INCONCLUSIVE  if the evidence is anything but VALID (oracle unavailable,
//	              expired, stale, bad signature, ...) or the registry status is
//	              unknown
//	VALID         only for found + hash match + ACTIVE + GRADUATED evidence
//
// Unavailable or bad evidence can therefore never yield INVALID.
func MapVerdict(r attestation.Report) string {
	if !r.Found {
		return model.VerdictNotFound
	}
	switch r.RegistryStatus {
	case "REVOKED":
		return model.VerdictRevoked
	case "SUPERSEDED":
		return model.VerdictSuperseded
	case "ACTIVE":
	default:
		return model.VerdictInconclusive
	}
	if !r.DocumentMatch {
		return model.VerdictInvalid
	}
	if r.EvidenceStatus != attestation.Valid {
		return model.VerdictInconclusive
	}
	switch r.AcademicStatus {
	case attestation.Graduated:
		return model.VerdictValid
	case attestation.NotGraduated, attestation.NoRecord:
		return model.VerdictInvalid
	}
	return model.VerdictInconclusive
}

// Message returns a plain-language Indonesian and English explanation for a
// non-technical verifier.
func Message(verdict string, r attestation.Report) string {
	switch verdict {
	case model.VerdictValid:
		msg := "Ijazah ASLI dan masih berlaku: berkas yang Anda periksa sama persis dengan yang diterbitkan, belum dicabut, dan pemegangnya masih tercatat lulus di sistem akademik. / " +
			"The diploma is GENUINE and in force: the file matches the one issued, it has not been revoked, and the academic records still show the holder as graduated."
		if r.IssuerRegistered && !r.IssuerEnabled {
			msg += " Catatan: penerbit ini sekarang dinonaktifkan untuk penerbitan baru; ijazah lama tetap diakui. / Note: this issuer is now disabled for new issuance; earlier diplomas remain recognised."
		}
		return msg
	case model.VerdictInvalid:
		if !r.DocumentMatch {
			return "Ijazah TIDAK VALID: isi berkas ini berbeda dari berkas yang tercatat saat diterbitkan (kemungkinan diubah atau bukan berkas asli). / " +
				"The diploma is NOT VALID: this file differs from the one recorded at issuance (it may have been altered or is not the original file)."
		}
		return "Ijazah TIDAK VALID: sistem akademik penerbit tidak menyatakan pemegangnya lulus. / " +
			"The diploma is NOT VALID: the issuer's academic records do not confirm that the holder graduated."
	case model.VerdictRevoked:
		return "Ijazah ini TELAH DICABUT oleh penerbitnya dan tidak boleh dipakai. / This diploma has been REVOKED by its issuer and must not be relied on."
	case model.VerdictSuperseded:
		msg := "Ijazah ini TELAH DIGANTI dengan versi yang lebih baru (misalnya karena koreksi data). Mintalah berkas versi terbaru kepada pemegangnya. / " +
			"This diploma has been SUPERSEDED by a newer version (for example after a correction). Ask the holder for the latest file."
		if r.ReplacedBy != "" {
			msg += " Versi pengganti / Replacement: " + r.ReplacedBy + "."
		}
		return msg
	case model.VerdictNotFound:
		return "Ijazah TIDAK DITEMUKAN: tidak ada catatan dengan nomor ini pada penerbit tersebut. Periksa kembali kode QR atau tautannya. / " +
			"The diploma was NOT FOUND: there is no record with this identifier for that issuer. Check the QR code or link again."
	default:
		return "Hasil BELUM DAPAT DIPASTIKAN: catatan ijazah ditemukan, tetapi status kelulusan dari sistem akademik penerbit tidak dapat dipastikan saat ini. Ini bukan berarti ijazah palsu; coba lagi nanti. / " +
			"The result is INCONCLUSIVE: the diploma record exists, but the academic status could not be confirmed with the issuer right now. This does not mean the diploma is fake; try again later."
	}
}
