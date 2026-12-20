// command attest itu helper smoke test, bukan oracle. bikin kunci Ed25519 buangan terus tanda
// tangan atestasi ISSUE v2.
//
//	attest genkey -out KEYFILE            simpen seed, print kunci publik (base64)
//	attest sign   -key KEYFILE -issuer ITBMSP -key-id ID -diploma-id D -digest HEX64
//	              [-nim N] [-challenge HEX64] [-status GRADUATED] [-purpose ISSUE]
//	                                        print envelope json dalam base64
package main

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
)

func main() {
	if len(os.Args) < 2 {
		fail("usage: attest genkey|sign [flags]")
	}
	switch os.Args[1] {
	case "genkey":
		genkey(os.Args[2:])
	case "sign":
		sign(os.Args[2:])
	default:
		fail("unknown subcommand %q", os.Args[1])
	}
}

func genkey(args []string) {
	fs := flag.NewFlagSet("genkey", flag.ExitOnError)
	out := fs.String("out", "", "file to write the base64 private seed to (mode 0600)")
	_ = fs.Parse(args)
	if *out == "" {
		fail("genkey: -out is required")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fail("generate key: %v", err)
	}
	seed := base64.StdEncoding.EncodeToString(priv.Seed())
	if err := os.WriteFile(*out, []byte(seed+"\n"), 0o600); err != nil {
		fail("write key file: %v", err)
	}
	fmt.Println(base64.StdEncoding.EncodeToString(pub))
}

func sign(args []string) {
	fs := flag.NewFlagSet("sign", flag.ExitOnError)
	keyFile := fs.String("key", "", "private seed file from genkey")
	issuer := fs.String("issuer", "", "issuer MSP ID")
	keyID := fs.String("key-id", "", "oracle key ID registered on the ledger")
	diplomaID := fs.String("diploma-id", "", "diploma ID")
	digest := fs.String("digest", "", "lowercase hex SHA-256 of the document")
	nim := fs.String("nim", "13520001", "synthetic student number; only its HMAC leaves this tool")
	challenge := fs.String("challenge", "", "64 hex chars; random when empty")
	status := fs.String("status", string(attestation.Graduated), "academic status to sign")
	purpose := fs.String("purpose", string(attestation.PurposeIssue), "ISSUE or VERIFY")
	validity := fs.Duration("validity", 4*time.Minute, "attestation lifetime (chaincode MaxAge is 5m)")
	_ = fs.Parse(args)

	raw, err := os.ReadFile(*keyFile)
	if err != nil {
		fail("read key file: %v", err)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(seed) != ed25519.SeedSize {
		fail("key file must hold a base64 %d-byte seed", ed25519.SeedSize)
	}
	signer, err := attestation.NewSigner(*issuer, *keyID, ed25519.NewKeyFromSeed(seed))
	if err != nil {
		fail("signer: %v", err)
	}
	if *challenge == "" {
		if *challenge, err = attestation.NewChallenge(); err != nil {
			fail("%v", err)
		}
	}
	req := attestation.Request{
		Purpose: attestation.Purpose(*purpose), IssuerMSP: *issuer, DiplomaID: *diplomaID,
		DocumentDigest: *digest, Challenge: *challenge,
	}
	var binding attestation.Binding
	if req.Purpose == attestation.PurposeIssue {
		// kunci hmac buangan, chaincode ga pernah lihat nim-nya
		binding = attestation.Binding{
			HolderRef:    hmacHex("smoke-holder-key", *nim),
			ClaimsDigest: hmacHex("smoke-claims-key", "claims-for-"+*nim),
		}
	}
	now := time.Now().UTC()
	envelope, err := signer.Sign(req, attestation.AcademicStatus(*status), now, now.Add(*validity), binding)
	if err != nil {
		fail("sign: %v", err)
	}
	fmt.Println(base64.StdEncoding.EncodeToString(envelope))
}

func hmacHex(key, msg string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(msg))
	return hex.EncodeToString(m.Sum(nil))
}

func fail(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "attest: "+format+"\n", a...)
	os.Exit(1)
}
