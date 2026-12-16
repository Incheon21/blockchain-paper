#!/usr/bin/env bash
# End-to-end smoke test against the native network (make native-fabric-up, then
# make native-fabric-deploy). Every step is a real peer CLI call with the real
# application identity and the endorsing peers the policy needs.
#
#   RegisterIssuer, RegisterOracleKey, IssueDiploma (attestation in the transient
#   map), refused issuances (NOT_GRADUATED, replayed challenge, wrong role),
#   VerifyDiploma, ReplaceDiploma, RevokeDiploma (and a repeated revoke),
#   ReadOracleKeys, GetDiplomaHistory, AnchorAuditLog, PurgeHolder,
#   then a failure drill: Regulator peer stopped (write fails, read works).
#
# Usage: native-fabric/smoke.sh [--no-drill] [--no-anchor]
#   --no-anchor skips AnchorAuditLog: the smoke anchor is a fake head hash, and the backend's
#   audit verify-chain would later report it as 'entries removed'.
set -euo pipefail
# shellcheck source=lib.sh
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

RUN_DRILL=1; RUN_ANCHOR=1
for a in "$@"; do
  case $a in
    --no-drill) RUN_DRILL=0 ;;
    --no-anchor) RUN_ANCHOR=0 ;;   # keep the on-chain audit anchors consistent with the backend's own audit log
    -h|--help) sed -n '2,16p' "${BASH_SOURCE[0]}"; exit 0 ;;
    *) die "unknown argument '$a'" ;;
  esac
done

TMP="$(mktemp -d "$TMP_DIR/smoke.XXXXXX" 2>/dev/null || { mkdir -p "$TMP_DIR"; mktemp -d "$TMP_DIR/smoke.XXXXXX"; })"
PASS=0; FAIL=0; SKIP=0
RESULTS=""
record() { # STATUS NAME [DETAIL]
  RESULTS="$RESULTS$(printf '%-5s %s%s' "$1" "$2" "${3:+  ($3)}")"$'\n'
  case $1 in PASS) PASS=$((PASS + 1));; FAIL) FAIL=$((FAIL + 1));; SKIP) SKIP=$((SKIP + 1));; esac
  printf '%-5s %s%s\n' "$1" "$2" "${3:+  ($3)}" >&2
}
restore() {
  rm -rf "$TMP"
  proc_alive orderer-univb || [ "$ORDERERS" != 3 ] || bash "$NF_DIR/fabric.sh" orderer-start univb >/dev/null 2>&1 || true
  proc_alive peer-regulator || { warn "restarting the Regulator peer"; bash "$NF_DIR/fabric.sh" peer-start regulator >/dev/null 2>&1 || true; }
}
trap restore EXIT

sha256() { shasum -a 256 | cut -d' ' -f1; }
ok_invoke() { printf '%s' "$1" | grep -q "Chaincode invoke successful"; }
code_of() { printf '%s' "$1" | grep -oE 'E_[A-Z_]+|MVCC_READ_CONFLICT|ENDORSEMENT_POLICY_FAILURE' | head -1; }
show() { printf '%s\n' "$1" | cut -c1-300 | sed 's/^/        /' >&2; }
hmac_hex() { printf '%s' "$2" | openssl dgst -sha256 -hmac "$1" | sed 's/^.*= *//'; }

invoke_retry() { # ATTEMPTS ORG USER ENDORSERS CTOR [TRANSIENT]
  local tries=$1 n=0 out
  shift
  while :; do
    n=$((n + 1))
    if out="$(cc_invoke "$@")" && ok_invoke "$out"; then printf '%s' "$out"; return 0; fi
    [ "$n" -lt "$tries" ] || { printf '%s' "$out"; return 1; }
    sleep 3
  done
}

# query on a peer until the output matches PATTERN (the peer commits asynchronously)
query_until() { # ORG USER CTOR PATTERN
  local i=0 res=""
  while [ "$i" -lt 15 ]; do
    res="$(cc_query "$1" "$2" "$3" || true)"
    printf '%s' "$res" | grep -Eq "$4" && { printf '%s' "$res"; return 0; }
    i=$((i + 1)); sleep 1
  done
  printf '%s' "$res"; return 1
}

# ---------------------------------------------------------------- preflight --
for o in $ORGS; do proc_alive "peer-$o" || die "peer-$o is not running. Run: make native-fabric-up"; done
cli_as itb "$(admin_of itb)" peer lifecycle chaincode querycommitted --channelID "$CHANNEL" --name "$CC_NAME" >/dev/null 2>&1 \
  || die "chaincode $CC_NAME is not committed on $CHANNEL. Run: make native-fabric-deploy"
log "smoke test on the native network: channel '$CHANNEL', chaincode '$CC_NAME'"

ATTEST="$BIN_DIR/attest"
if [ ! -x "$ATTEST" ] || [ "$NET_DIR/tools/attest/main.go" -nt "$ATTEST" ]; then
  (cd "$NET_DIR/tools/attest" && go build -o "$ATTEST" .) || die "cannot build network/tools/attest"
fi

STAMP="$(date +%s)"
KEY_ID="smoke-$STAMP"
NIM_BASE="135${STAMP: -5}"   # synthetic and unique per run: a holder can have only one ACTIVE diploma
NIM_A="${NIM_BASE}1"; NIM_B="${NIM_BASE}2"; NIM_C="${NIM_BASE}3"
NAME_A="Budi Santoso"; NAME_B="Siti Rahmawati"      # sample personal data: must never reach the ledger
ID_A="smk-$STAMP-a"; ID_A2="smk-$STAMP-a2"; ID_B="smk-$STAMP-b"; ID_C="smk-$STAMP-c"
D_A="$(printf 'smoke-pdf-%s' "$ID_A" | sha256)"; D_A2="$(printf 'smoke-pdf-%s' "$ID_A2" | sha256)"
D_B="$(printf 'smoke-pdf-%s' "$ID_B" | sha256)"; D_C="$(printf 'smoke-pdf-%s' "$ID_C" | sha256)"

# ---------------------------------------------------------- 1. governance ---
register_issuer() { # MSP
  local msp=$1 org out
  org="$(org_of_msp "$msp")"
  if cc_query itb itb-reader "$(ctor ReadIssuer "$msp")" 2>&1 | grep -q "\"mspId\""; then
    record PASS "1. RegisterIssuer $msp" "already registered"; return 0
  fi
  if out="$(invoke_retry 3 regulator regulator-governanceAdmin "regulator $org" "$(ctor RegisterIssuer "$msp")")"; then
    record PASS "1. RegisterIssuer $msp" "endorsed by Regulator + $org peers"
  else
    record FAIL "1. RegisterIssuer $msp"; show "$out"
  fi
}
register_issuer ITBMSP
register_issuer UnivBMSP

PUB="$("$ATTEST" genkey -out "$TMP/oracle.key")"   # throwaway oracle key
for pair in "ITBMSP itb" "UnivBMSP univb"; do
  set -- $pair
  if out="$(invoke_retry 3 regulator regulator-governanceAdmin "regulator $2" "$(ctor RegisterOracleKey "$1" "$KEY_ID" "$PUB")")"; then
    record PASS "2. RegisterOracleKey $1/$KEY_ID"
  else
    record FAIL "2. RegisterOracleKey $1/$KEY_ID"; show "$out"
  fi
done
keys="$(query_until itb itb-reader "$(ctor ReadOracleKeys ITBMSP)" "$KEY_ID" || true)"
if printf '%s' "$keys" | grep -q "$KEY_ID" && ! printf '%s' "$keys" | grep -q '"revokedAt"'; then
  record PASS "2b. ReadOracleKeys ITBMSP" "$KEY_ID registered, not revoked"
else
  record FAIL "2b. ReadOracleKeys ITBMSP"; show "$keys"
fi

sign() { "$ATTEST" sign -key "$TMP/oracle.key" -key-id "$KEY_ID" -issuer "$1" -diploma-id "$2" -digest "$3" "${@:4}"; }
transient() { printf '{"attestation":"%s"}' "$1"; }

# ----------------------------------------------------------- 3. issuance ----
# negative: the oracle says NOT_GRADUATED
bad_id="$ID_A-ng"; bad_d="$(printf 'bad-%s' "$bad_id" | sha256)"
att="$(sign ITBMSP "$bad_id" "$bad_d" -status NOT_GRADUATED)"
out="$(cc_invoke itb itb-registrar "regulator itb" "$(ctor IssueDiploma "$bad_id" "$bad_d")" "$(transient "$att")")" || true
if ok_invoke "$out"; then record FAIL "3a. IssueDiploma with a NOT_GRADUATED attestation" "was accepted"
else record PASS "3a. NOT_GRADUATED attestation refused" "$(code_of "$out")"; fi

# negative: a reader may not issue
att="$(sign ITBMSP "$bad_id" "$bad_d")"
out="$(cc_invoke itb itb-reader "regulator itb" "$(ctor IssueDiploma "$bad_id" "$bad_d")" "$(transient "$att")")" || true
if ok_invoke "$out"; then record FAIL "3b. IssueDiploma by role=reader" "was accepted"
else record PASS "3b. IssueDiploma by role=reader refused" "$(code_of "$out")"; fi

# positive: A (NIM_A) and B (NIM_B) at ITB, C (NIM_C) at UnivB
CHALLENGE_A="$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
att="$(sign ITBMSP "$ID_A" "$D_A" -challenge "$CHALLENGE_A" -nim "$NIM_A")"
if out="$(invoke_retry 3 itb itb-registrar "regulator itb" "$(ctor IssueDiploma "$ID_A" "$D_A")" "$(transient "$att")")"; then
  record PASS "3. IssueDiploma $ID_A (ITBMSP)" "attestation verified on-chain"
else record FAIL "3. IssueDiploma $ID_A"; show "$out"; fi

# negative: the same challenge again for another diploma
att="$(sign ITBMSP "$ID_B" "$D_B" -challenge "$CHALLENGE_A" -nim "$NIM_B")"
out="$(cc_invoke itb itb-registrar "regulator itb" "$(ctor IssueDiploma "$ID_B" "$D_B")" "$(transient "$att")")" || true
if ok_invoke "$out"; then record FAIL "3c. replayed challenge" "second issuance was accepted"
else record PASS "3c. replayed attestation challenge refused" "$(code_of "$out")"; fi

# negative: a second ACTIVE diploma for the same holder
att="$(sign ITBMSP "$ID_B" "$D_B" -nim "$NIM_A")"
out="$(cc_invoke itb itb-registrar "regulator itb" "$(ctor IssueDiploma "$ID_B" "$D_B")" "$(transient "$att")")" || true
if ok_invoke "$out"; then record FAIL "3d. second ACTIVE diploma for one holder" "was accepted"
else record PASS "3d. second ACTIVE diploma for the same holder refused" "$(code_of "$out")"; fi

att="$(sign ITBMSP "$ID_B" "$D_B" -nim "$NIM_B")"
if out="$(invoke_retry 3 itb itb-registrar "regulator itb" "$(ctor IssueDiploma "$ID_B" "$D_B")" "$(transient "$att")")"; then
  record PASS "3e. IssueDiploma $ID_B (ITBMSP)"
else record FAIL "3e. IssueDiploma $ID_B"; show "$out"; fi

att="$(sign UnivBMSP "$ID_C" "$D_C" -nim "$NIM_C")"
if out="$(invoke_retry 3 univb univb-registrar "regulator univb" "$(ctor IssueDiploma "$ID_C" "$D_C")" "$(transient "$att")")"; then
  record PASS "3f. IssueDiploma $ID_C (UnivBMSP)" "endorsed by Regulator + UnivB, collection holders_UnivBMSP"
else record FAIL "3f. IssueDiploma $ID_C"; show "$out"; fi

# ----------------------------------------------------------- 4. verify ------
res="$(query_until itb itb-reader "$(ctor VerifyDiploma ITBMSP "$ID_A" "$D_A")" '"found": *true' || true)"
if printf '%s' "$res" | grep -Eq '"documentMatch": *true' && printf '%s' "$res" | grep -q ACTIVE; then
  record PASS "4. VerifyDiploma $ID_A" "found, documentMatch=true, ACTIVE"
else record FAIL "4. VerifyDiploma $ID_A"; show "$res"; fi
res="$(cc_query itb itb-reader "$(ctor VerifyDiploma ITBMSP "$ID_A" "$(printf tampered | sha256)")" || true)"
if printf '%s' "$res" | grep -Eq '"documentMatch": *false'; then record PASS "4b. VerifyDiploma with a tampered digest" "documentMatch=false"
else record FAIL "4b. VerifyDiploma with a tampered digest"; show "$res"; fi
res="$(query_until itb itb-reader "$(ctor VerifyDiploma UnivBMSP "$ID_C" "$D_C")" '"found": *true' || true)"
printf '%s' "$res" | grep -Eq '"documentMatch": *true' && record PASS "4c. VerifyDiploma $ID_C (UnivBMSP)" "queried through the ITB peer" \
  || { record FAIL "4c. VerifyDiploma $ID_C"; show "$res"; }

# ----------------------------------------------------------- 5. replace -----
att="$(sign ITBMSP "$ID_A2" "$D_A2" -nim "$NIM_A")"
if out="$(invoke_retry 3 itb itb-issuerAdmin "regulator itb" "$(ctor ReplaceDiploma "$ID_A" "$ID_A2" "$D_A2" DOCUMENT_REISSUED)" "$(transient "$att")")"; then
  old="$(query_until itb itb-reader "$(ctor VerifyDiploma ITBMSP "$ID_A" "$D_A")" SUPERSEDED || true)"
  new="$(query_until itb itb-reader "$(ctor VerifyDiploma ITBMSP "$ID_A2" "$D_A2")" '"version": *2' || true)"
  if printf '%s' "$old" | grep -q SUPERSEDED && printf '%s' "$new" | grep -q ACTIVE; then
    record PASS "5. ReplaceDiploma $ID_A -> $ID_A2" "old SUPERSEDED, new ACTIVE version 2"
  else record FAIL "5. ReplaceDiploma" "state after commit is wrong"; show "$old"; show "$new"; fi
else record FAIL "5. ReplaceDiploma $ID_A -> $ID_A2"; show "$out"; fi

# ----------------------------------------------------------- 6. revoke ------
if out="$(invoke_retry 3 itb itb-issuerAdmin "regulator itb" "$(ctor RevokeDiploma "$ID_A2" FRAUD_CONFIRMED)")"; then
  res="$(query_until itb itb-reader "$(ctor VerifyDiploma ITBMSP "$ID_A2" "$D_A2")" REVOKED || true)"
  printf '%s' "$res" | grep -q REVOKED && record PASS "6. RevokeDiploma $ID_A2" "VerifyDiploma reports REVOKED" \
    || { record FAIL "6. RevokeDiploma $ID_A2" "status not REVOKED"; show "$res"; }
else record FAIL "6. RevokeDiploma $ID_A2"; show "$out"; fi
out="$(cc_invoke itb itb-issuerAdmin "regulator itb" "$(ctor RevokeDiploma "$ID_A2" FRAUD_CONFIRMED)")" || true
if ok_invoke "$out"; then record FAIL "6b. repeated RevokeDiploma" "was accepted"
else record PASS "6b. repeated RevokeDiploma refused" "$(code_of "$out")"; fi
out="$(cc_invoke univb univb-issuerAdmin "regulator univb" "$(ctor RevokeDiploma "$ID_B" ADMIN_ERROR)")" || true
if ok_invoke "$out"; then record FAIL "6c. UnivB revokes an ITB diploma" "was accepted"
else record PASS "6c. UnivB cannot revoke an ITB diploma" "$(code_of "$out")"; fi

# ----------------------------------------------- 7. history, anchors, purge --
hist="$(cc_query itb itb-reader "$(ctor GetDiplomaHistory ITBMSP "$ID_A")" || true)"
n="$(printf '%s' "$hist" | grep -o '"txId"' | wc -l | tr -d ' ')"
if [ "$n" -ge 2 ]; then record PASS "7. GetDiplomaHistory $ID_A" "$n history entries (issue, supersede)"
else record FAIL "7. GetDiplomaHistory $ID_A"; show "$hist"; fi

if [ "$RUN_ANCHOR" = 1 ]; then
HEAD="$(printf 'audit-head-%s' "$STAMP" | sha256)"
if out="$(invoke_retry 3 regulator regulator-governanceAdmin "regulator itb" "$(ctor AnchorAuditLog "$HEAD" 42)")"; then
  anch="$(query_until itb itb-reader "$(ctor ReadAuditAnchors)" "$HEAD" || true)"
  printf '%s' "$anch" | grep -q "$HEAD" && record PASS "8. AnchorAuditLog + ReadAuditAnchors" "anchor ${HEAD:0:12}... stored" \
    || { record FAIL "8. ReadAuditAnchors" "anchor not visible"; show "$anch"; }
else record FAIL "8. AnchorAuditLog"; show "$out"; fi
else record SKIP "8. AnchorAuditLog" "--no-anchor"; fi

if out="$(invoke_retry 3 regulator regulator-governanceAdmin "regulator itb" "$(ctor PurgeHolder "$ID_A2")")"; then
  record PASS "9. PurgeHolder $ID_A2" "private holder entries of the replacement chain erased"
else record FAIL "9. PurgeHolder $ID_A2"; show "$out"; fi
res="$(cc_query itb itb-reader "$(ctor ReadDiploma ITBMSP "$ID_A2")" || true)"
printf '%s' "$res" | grep -q REVOKED && record PASS "9b. diploma record intact after PurgeHolder" "public record untouched" \
  || { record FAIL "9b. diploma record after PurgeHolder"; show "$res"; }

# --------------------------------------------------------- state for inspect --
{
  echo "# sample personal data and pseudonyms used by the smoke test (privacy-check scans for these)"
  echo "personal $NIM_A"; echo "personal $NIM_B"; echo "personal $NIM_C"; echo "personal $NAME_A"; echo "personal $NAME_B"
  echo "holderRef $(hmac_hex smoke-holder-key "$NIM_A") ITBMSP purged"       # erased by PurgeHolder in step 9
  echo "holderRef $(hmac_hex smoke-holder-key "$NIM_B") ITBMSP active"
  echo "holderRef $(hmac_hex smoke-holder-key "$NIM_C") UnivBMSP active"
} > "$RUN_DIR/smoke-sensitive.txt"
printf 'SMOKE_ID_A=%s\nSMOKE_ID_A2=%s\nSMOKE_ID_B=%s\nSMOKE_ID_C=%s\nSMOKE_KEY_ID=%s\n' "$ID_A" "$ID_A2" "$ID_B" "$ID_C" "$KEY_ID" > "$RUN_DIR/smoke-state.env"

# ------------------------------------------------------- 10. failure drill ---
if [ "$RUN_DRILL" = 1 ]; then
  log "failure drill: Regulator peer stopped (the endorsement policy needs it)"
  bash "$NF_DIR/fabric.sh" peer-stop regulator >/dev/null 2>&1
  drill_ctor="$(ctor SetIssuerEnabled UnivBMSP true)"
  # An ITB-only endorsement cannot satisfy AND(Regulator, OR(ITB, UnivB)): the tx is ordered and then
  # marked ENDORSEMENT_POLICY_FAILURE at commit, so it does not change state.
  out="$(CLI_VIA=itb cc_invoke regulator regulator-governanceAdmin "itb" "$drill_ctor")" || true
  if ok_invoke "$out"; then record FAIL "10a. write with the Regulator peer stopped" "unexpectedly succeeded"
  else record PASS "10a. write with the Regulator peer stopped fails" "$(printf '%s' "$out" | grep -oE 'ENDORSEMENT_POLICY_FAILURE|no endorsement|failed to' | head -1)"; fi
  if res="$(cc_query itb itb-reader "$(ctor ReadIssuer ITBMSP)")" && printf '%s' "$res" | grep -q ITBMSP; then
    record PASS "10b. read with the Regulator peer stopped" "served by peer0.itb.local"
  else record FAIL "10b. read with the Regulator peer stopped"; show "${res:-}"; fi
  bash "$NF_DIR/fabric.sh" peer-start regulator >/dev/null 2>&1
  if out="$(invoke_retry 10 regulator regulator-governanceAdmin "regulator itb" "$drill_ctor")"; then
    record PASS "10c. write after restarting the Regulator peer"
  else record FAIL "10c. write after restarting the Regulator peer"; show "$out"; fi
  if [ "$ORDERERS" = 3 ]; then
    bash "$NF_DIR/fabric.sh" orderer-stop univb >/dev/null 2>&1
    if out="$(invoke_retry 6 regulator regulator-governanceAdmin "regulator itb" "$drill_ctor")"; then
      record PASS "10d. write with one of 3 orderers stopped" "Raft quorum 2/3"
    else record FAIL "10d. write with one of 3 orderers stopped"; show "$out"; fi
    bash "$NF_DIR/fabric.sh" orderer-start univb >/dev/null 2>&1
  fi
else
  record SKIP "10. failure drill" "--no-drill"
fi

printf '\n=== native smoke summary: %d passed, %d failed, %d skipped ===\n%s' "$PASS" "$FAIL" "$SKIP" "$RESULTS" >&2
info "inspect the real ledger now: make native-fabric-inspect ARGS=blocks   (or ARGS=privacy-check)"
[ "$FAIL" -eq 0 ]
