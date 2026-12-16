# Signed academic attestations

A separate Go module (standard library only) for the part of verification that the ledger cannot do: asking the issuing institution what its academic records say. The module never talks to Fabric. The chaincode imports it as a library to verify ISSUE attestations during endorsement (keys from the ledger, time from the transaction timestamp); the backend uses it for VERIFY attestations. The oracle service uses `Signer`. The normative description is `contracts/attestation-v2.md`.

Status: a specification-following prototype with unit tests and a simulated oracle. It has not been run against a real institutional system, and it has no formal security analysis, so do not describe it as proven secure.

## Protocol

1. The verifier creates a fresh 256-bit random challenge for each request (`NewChallenge`).
2. The oracle answers with an `Envelope`: a key ID, the exact payload bytes, and an Ed25519 signature over those bytes.
3. The signed payload (version 2) holds: version, purpose (`ISSUE` or `VERIFY`), issuer MSP, diploma ID, document digest, academic status (`GRADUATED`, `NOT_GRADUATED`, `NO_RECORD`), holderRef, claimsDigest, challenge, observed-at, expires-at, and key ID. `holderRef` and `claimsDigest` are required for ISSUE and empty for VERIFY. They are HMAC outputs computed by the oracle with keys the registrar never sees, so the registrar cannot compute or choose a holder identifier. No name, NIM, program or graduation date appears in the payload (`TestPayloadIsPIIFree`).
4. `Verifier.Verify` checks, in this order: evidence present, request well-formed, envelope parses, key trusted for that issuer, signature over the raw payload bytes, payload parses strictly (an ISSUE payload without a well-formed holderRef and claimsDigest is `MALFORMED`), purpose, bindings (issuer, diploma ID, digest, key ID), challenge, then time (not yet valid, expired, stale).
5. A `VALID` `Result` also carries `HolderRef`, `ClaimsDigest` and `PayloadDigest` (hex SHA-256 of the exact signed payload bytes; the chaincode stores it as `attestationDigest`).
6. Only a `VALID` result exposes an academic status. `Combine` merges it with the registry answer into a `Report` and sets the academic status to `INCONCLUSIVE` for every other outcome, including `UNAVAILABLE`. An unreachable or expired oracle is never reported as "not graduated".

Outcomes: `VALID`, `UNAVAILABLE`, `MALFORMED`, `UNKNOWN_KEY`, `BAD_SIGNATURE`, `PURPOSE_MISMATCH`, `BINDING_MISMATCH`, `CHALLENGE_MISMATCH`, `EXPIRED`, `STALE`, `NOT_YET_VALID`.

Design choices to know about:

- The signature is checked over the exact payload bytes before any payload field is parsed, so an unauthenticated sender cannot make the verifier interpret payload content. The outer envelope is parsed first, to read the key ID and byte strings and find the key. The key ID is only a lookup hint; the signed payload must repeat it.
- Signatures use Ed25519ctx (RFC 8032, Section 5.1) with the context string `diploma-attestation-v2`, so a plain Ed25519 signature over the same bytes, or a signature made under the old `diploma-attestation-v1` context, does not verify here (`TestV1SignatureRejected`). A payload with `version` 1 is `MALFORMED`. RFC 8032 is an IRTF informational RFC, not a peer-reviewed paper. Go's standard library supports Ed25519ctx. The backend and oracle are Go, so this is not a problem today; many non-Go libraries expose only plain Ed25519, so check before building a non-Go verifier. If they do not, the alternative is plain Ed25519 with the context string placed inside the signed payload.
- `Verify` checks that the attestation echoes the challenge in the request it is given. It cannot tell whether that challenge was fresh. Replay protection therefore needs the caller to generate a new challenge for every request, keep it for the life of that request, and never reuse it. Reuse of a challenge within the freshness window lets a captured attestation verify again (`TestVerifyAloneCannotDetectChallengeReuse`). `ChallengeBook` helps by issuing challenges, redeeming each once, and expiring them; the backend must still call it.
- The freshness policy has `MaxAge`, `ClockSkew` and an injectable clock `Now`. The defaults (5 minutes, 1 minute) are placeholders, not tuned values. Expiry is strict. The chaincode sets `Policy.Now` to the transaction timestamp so all endorsers reach the same verdict; it never calls `time.Now`.
- Purpose binding: a `VERIFY` attestation presented for issuance (or the reverse) is `PURPOSE_MISMATCH`, so evidence from a public verification cannot authorize issuing a document. This is an addition to the contract's outcome list (the contract allows extending names).
- `NOT_GRADUATED` and `NO_RECORD` ISSUE attestations still need a holderRef and claimsDigest, because the oracle computes them from the submitted claims; the chaincode refuses to issue on them anyway.
- `Report` has no overall verdict. How to weigh "revoked but graduated" or "active but evidence unavailable" is left to the relying party.
- The ledger answer has no diploma identifier. `Combine` takes the `Request`, copies its identifiers into the `Report`, and downgrades VALID evidence whose payload does not match that request, but it cannot check that the registry answer was fetched for the same diploma. The caller must pair them correctly.
- `Verify` returns `MALFORMED` for an invalid `Request` as well as for bad evidence, so a caller bug can look like a bad attestation. `Result` has exported fields; only results returned by `Verify` should be trusted.

## What this does not establish

- A valid signature shows who signed and that the bytes are unchanged. It does not show that the academic record behind it is true.
- If an attacker controls both the issuer's registry entries and its signing key, the verifier sees the same report as for a genuine graduate. `TestBothCompromisedIsUndetectable` demonstrates this in the simulation (honest oracle says `NO_RECORD`, attacker's oracle signs `GRADUATED` with the stolen key, reports are identical). It illustrates the trust boundary; it is not a measurement. The design does not detect this case.
- How a verifier learns an issuer's public key (`TrustKey`) is out of scope. A key delivered through the same channel as the attestation proves nothing.
- Key storage, rotation policy, and revocation distribution are not implemented beyond `RemoveKey`.
- holderRef and claimsDigest are only as private as the oracle's HMAC keys and as the NIM space is large. NIMs are low-entropy; whoever obtains the holder HMAC key can enumerate them. Treat the keys as secrets, and see the chaincode README for what the pseudonyms do on the ledger.
- Request-level privacy, rate limiting, and oracle authentication are not implemented. Presenter identity is a separate problem.
- `SimulatedOracle` is for synthetic experiments only. It is not evidence about any real institution's systems.

## Use

```go
v := attestation.NewVerifier(attestation.DefaultPolicy)
v.TrustKey("UniversityMSP", "key-2026-1", publicKey) // in production: keys read from the ledger (ReadOracleKeys)

challenges := attestation.NewChallengeBook(time.Minute)
challenge, _ := challenges.Issue()
req := attestation.Request{Purpose: attestation.PurposeVerify, IssuerMSP: "UniversityMSP", DiplomaID: "diploma-001", DocumentDigest: digest, Challenge: challenge}
evidence := v.Fetch(oracle, req)               // any Oracle; errors become UNAVAILABLE
if evidence.Status == attestation.Valid && !challenges.Consume(challenge) {
	evidence = attestation.Result{Status: attestation.ChallengeMismatch} // reused or expired challenge
}
report := attestation.Combine(req, registryResult, evidence)
```

Signing (oracle side):

```go
signer, _ := attestation.NewSigner("ITBMSP", "key-2026-1", privateKey)
// VERIFY: empty Binding. ISSUE: holderRef and claimsDigest computed by the oracle.
raw, _ := signer.Sign(req, attestation.Graduated, observedAt, expiresAt,
	attestation.Binding{HolderRef: holderRef, ClaimsDigest: claimsDigest})
```

`SimulatedOracle` accepts both purposes; `SetBinding` sets the ISSUE binding per diploma, otherwise `SyntheticBinding(diplomaID)` is used.

`RegistryResult` mirrors the chaincode's `VerifyDiploma` JSON, so a backend can decode the ledger answer straight into it.

## Check

```sh
make check   # from the repository root; also runs gofmt and go vet
```
