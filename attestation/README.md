# Signed academic attestations

A separate Go module (standard library only) for the part of verification that the ledger cannot do: asking the issuing institution, at verification time, what its academic records say. Queries to the institution run outside the chaincode, and this module never talks to Fabric.

Status: a specification-following prototype with unit tests and a simulated oracle. It has not been run against a real institutional system, and it has no formal security analysis, so do not describe it as proven secure.

## Protocol

1. The verifier creates a fresh 256-bit random challenge for each request (`NewChallenge`).
2. The oracle answers with an `Envelope`: a key ID, the exact payload bytes, and an Ed25519 signature over those bytes.
3. The signed payload holds: version, issuer MSP, diploma ID, document digest, academic status (`GRADUATED`, `NOT_GRADUATED`, `NO_RECORD`), challenge, observed-at, expires-at, and key ID.
4. `Verifier.Verify` checks, in this order: evidence present, request well-formed, envelope parses, key trusted for that issuer, signature over the raw payload bytes, payload parses strictly, bindings (issuer, diploma ID, digest, key ID), challenge, then time (not yet valid, expired, stale).
5. Only a `VALID` result exposes an academic status. `Combine` merges it with the registry answer into a `Report` and sets the academic status to `INCONCLUSIVE` for every other outcome, including `UNAVAILABLE`. An unreachable or expired oracle is never reported as "not graduated".

Outcomes: `VALID`, `UNAVAILABLE`, `MALFORMED`, `UNKNOWN_KEY`, `BAD_SIGNATURE`, `BINDING_MISMATCH`, `CHALLENGE_MISMATCH`, `EXPIRED`, `STALE`, `NOT_YET_VALID`.

Design choices to know about:

- The signature is checked over the exact payload bytes before any payload field is parsed, so an unauthenticated sender cannot make the verifier interpret payload content. The outer envelope is parsed first, to read the key ID and byte strings and find the key. The key ID is only a lookup hint; the signed payload must repeat it.
- Signatures use Ed25519ctx (RFC 8032, Section 5.1) with the context string `diploma-attestation-v1`, so a plain Ed25519 signature over the same bytes, made for another purpose, does not verify here. RFC 8032 is an IRTF informational RFC, not a peer-reviewed paper. Go's standard library supports Ed25519ctx. I have not checked whether the planned TypeScript backend's libraries do; many non-Go libraries expose only plain Ed25519, so check before building a non-Go verifier. If they do not, the alternative is plain Ed25519 with the context string placed inside the signed payload.
- `Verify` checks that the attestation echoes the challenge in the request it is given. It cannot tell whether that challenge was fresh. Replay protection therefore needs the caller to generate a new challenge for every request, keep it for the life of that request, and never reuse it. Reuse of a challenge within the freshness window lets a captured attestation verify again (`TestVerifyAloneCannotDetectChallengeReuse`). `ChallengeBook` helps by issuing challenges, redeeming each once, and expiring them; the backend must still call it.
- The freshness policy has two numbers, `MaxAge` and `ClockSkew`. The defaults (5 minutes, 1 minute) are placeholders, not tuned values. Expiry is strict.
- `Report` has no overall verdict. How to weigh "revoked but graduated" or "active but evidence unavailable" is left to the relying party.
- The ledger answer has no diploma identifier. `Combine` takes the `Request`, copies its identifiers into the `Report`, and downgrades VALID evidence whose payload does not match that request, but it cannot check that the registry answer was fetched for the same diploma. The caller must pair them correctly.
- `Verify` returns `MALFORMED` for an invalid `Request` as well as for bad evidence, so a caller bug can look like a bad attestation. `Result` has exported fields; only results returned by `Verify` should be trusted.

## What this does not establish

- A valid signature shows who signed and that the bytes are unchanged. It does not show that the academic record behind it is true.
- If an attacker controls both the issuer's registry entries and its signing key, the verifier sees the same report as for a genuine graduate. `TestBothCompromisedIsUndetectable` demonstrates this in the simulation (honest oracle says `NO_RECORD`, attacker's oracle signs `GRADUATED` with the stolen key, reports are identical). It illustrates the trust boundary; it is not a measurement. The design does not detect this case.
- How a verifier learns an issuer's public key (`TrustKey`) is out of scope. A key delivered through the same channel as the attestation proves nothing.
- Key storage, rotation policy, and revocation distribution are not implemented beyond `RemoveKey`.
- Request-level privacy, rate limiting, and oracle authentication are not implemented. Presenter identity is a separate problem.
- `SimulatedOracle` is for synthetic experiments only. It is not evidence about any real institution's systems.

## Use

```go
v := attestation.NewVerifier(attestation.DefaultPolicy)
v.TrustKey("UniversityMSP", "key-2026-1", publicKey)

challenges := attestation.NewChallengeBook(time.Minute)
challenge, _ := challenges.Issue()
req := attestation.Request{IssuerMSP: "UniversityMSP", DiplomaID: "diploma-001", DocumentDigest: digest, Challenge: challenge}
evidence := v.Fetch(oracle, req)               // any Oracle; errors become UNAVAILABLE
if evidence.Status == attestation.Valid && !challenges.Consume(challenge) {
	evidence = attestation.Result{Status: attestation.ChallengeMismatch} // reused or expired challenge
}
report := attestation.Combine(req, registryResult, evidence)
```

`RegistryResult` mirrors the chaincode's `VerifyDiploma` JSON, so a backend can decode the ledger answer straight into it.

## Check

```sh
make check   # from the repository root; also runs gofmt and go vet
```
