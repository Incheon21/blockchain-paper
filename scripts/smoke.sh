#!/usr/bin/env bash
# End-to-end smoke test against a running network (network/network.sh up, then
# network/network.sh deploy-cc). Steps:
#   1. RegisterIssuer ITBMSP (and UnivBMSP) as the Regulator governance admin
#   2. RegisterOracleKey with a throwaway Ed25519 key
#   3. IssueDiploma with a v2 attestation (negative checks: NOT_GRADUATED, replayed challenge)
#   4. VerifyDiploma (match and mismatch)
#   5. RevokeDiploma, then VerifyDiploma again
#   6. Failure drill: stop one orderer (writes continue), stop the Regulator
#      peer (writes fail, reads continue), restart both
# Steps 2-5 are SKIPPED, with a message, when the deployed chaincode has no
# oracle-key/attestation support yet or the attestation helper does not build.
#
# Usage: scripts/smoke.sh [--no-drill]
set -euo pipefail

# shellcheck source=../network/scripts/lib.sh
. "$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)/network/scripts/lib.sh"

RUN_DRILL=1
for a in "$@"; do
  case $a in
    --no-drill) RUN_DRILL=0 ;;
    -h|--help) sed -n '2,15p' "${BASH_SOURCE[0]}"; exit 0 ;;
    *) die "unknown argument '$a'" ;;
  esac
done

TMP="$(mktemp -d)"
PASS=0; FAIL=0; SKIP=0
RESULTS=""
record() { # STATUS NAME [DETAIL]
  RESULTS="$RESULTS$(printf '%-5s %s%s' "$1" "$2" "${3:+  ($3)}")"$'\n'
  case $1 in PASS) PASS=$((PASS + 1));; FAIL) FAIL=$((FAIL + 1));; SKIP) SKIP=$((SKIP + 1));; esac
  printf '%-5s %s%s\n' "$1" "$2" "${3:+  ($3)}" >&2
}

restore_nodes() {
  local c
  for c in orderer0.univb.local peer0.regulator.local; do
    container_running "$c" || { warn "restarting $c"; docker start "$c" >/dev/null 2>&1 || true; }
  done
}
cleanup() { rm -rf "$TMP"; restore_nodes; }
trap cleanup EXIT

sha256() { if command -v shasum >/dev/null 2>&1; then shasum -a 256 | cut -d' ' -f1; else sha256sum | cut -d' ' -f1; fi; }
ok_invoke() { printf '%s' "$1" | grep -q "Chaincode invoke successful"; }
show() { printf '%s\n' "$1" | sed 's/^/        /' >&2; }

# invoke with retries: a Raft leader change can make the first attempt time out.
invoke_retry() { # ATTEMPTS ORG USER ENDORSERS CTOR [TRANSIENT]
  local tries=$1 n=0 out
  shift
  while :; do
    n=$((n + 1))
    if out="$(cc_invoke "$@")" && ok_invoke "$out"; then printf '%s' "$out"; return 0; fi
    [ "$n" -lt "$tries" ] || { printf '%s' "$out"; return 1; }
    sleep 5
  done
}

# --------------------------------------------------------------- preflight --
preflight
require_cli
cli_as itb "$(admin_of itb)" peer lifecycle chaincode querycommitted --channelID "$CHANNEL" --name "$CC_NAME" >/dev/null 2>&1 \
  || die "chaincode $CC_NAME is not committed on $CHANNEL. Run: network/network.sh deploy-cc"
log "smoke test against channel '$CHANNEL', chaincode '$CC_NAME'"

# ------------------------------------------- 1. RegisterIssuer (governance) --
register_issuer() { # MSP ENDORSER_ORG
  local msp=$1 org out
  org="$(org_of_msp "$msp")"
  if cc_query itb itb-reader "$(ctor ReadIssuer "$msp")" >/dev/null 2>&1; then
    record PASS "1. RegisterIssuer $msp" "already registered"
    return 0
  fi
  if out="$(invoke_retry 3 regulator regulator-governanceAdmin "regulator $2" "$(ctor RegisterIssuer "$msp")")"; then
    record PASS "1. RegisterIssuer $msp" "endorsed by Regulator + $org"
  else
    record FAIL "1. RegisterIssuer $msp"; show "$out"
    if printf '%s' "$out" | grep -q "AuthorityMSP"; then
      warn "the deployed chaincode still expects AuthorityMSP (pre-RegulatorMSP version); redeploy a newer chaincode"
    fi
  fi
}
register_issuer ITBMSP itb
register_issuer UnivBMSP univb

# --------------------------------------------- 2. RegisterOracleKey (v2) -----
ATT_OK=1
if ! (cd "$NET_DIR/tools/attest" && go build -o "$TMP/attest" . ) >"$TMP/build.log" 2>&1; then
  ATT_OK=0
  record SKIP "2-5. issue/verify/revoke lifecycle" "attestation helper does not build (attestation v2 not ready?)"
  show "$(tail -5 "$TMP/build.log")"
fi

KEY_ID="smoke-$(date +%s)"
if [ "$ATT_OK" = 1 ]; then
  PUB="$("$TMP/attest" genkey -out "$TMP/oracle.key")"
  out="$(cc_invoke regulator regulator-governanceAdmin "regulator itb" "$(ctor RegisterOracleKey ITBMSP "$KEY_ID" "$PUB")")" || true
  if ok_invoke "$out"; then
    keys="$(cc_query itb itb-reader "$(ctor ReadOracleKeys ITBMSP)" || true)"
    if printf '%s' "$keys" | grep -q "$KEY_ID"; then
      record PASS "2. RegisterOracleKey ITBMSP/$KEY_ID" "visible in ReadOracleKeys"
    else
      record FAIL "2. RegisterOracleKey ITBMSP/$KEY_ID" "not visible in ReadOracleKeys"; show "$keys"
      ATT_OK=0
    fi
  elif printf '%s' "$out" | grep -qiE "RegisterOracleKey.*(not found|does not exist|unknown)|(not found|does not exist|unknown).*RegisterOracleKey"; then
    ATT_OK=0
    record SKIP "2-5. oracle key, issue, verify, revoke" "deployed chaincode has no RegisterOracleKey (pre-v2); redeploy the v2 chaincode"
  else
    ATT_OK=0
    record FAIL "2. RegisterOracleKey ITBMSP/$KEY_ID"; show "$out"
  fi
fi

# ------------------------------------------------------- 3. IssueDiploma ----
DIPLOMA_ID="smoke-$(date +%s)"
DIGEST="$(printf 'smoke-diploma-%s' "$DIPLOMA_ID" | sha256)"
if [ "$ATT_OK" = 1 ]; then
  sign() { "$TMP/attest" sign -key "$TMP/oracle.key" -issuer ITBMSP -key-id "$KEY_ID" -diploma-id "$1" -digest "$2" "${@:3}"; }
  transient() { printf '{"attestation":"%s"}' "$1"; }

  # negative: the oracle says NOT_GRADUATED, the chaincode must refuse
  bad_id="$DIPLOMA_ID-ng"
  bad_digest="$(printf 'smoke-bad-%s' "$bad_id" | sha256)"
  att="$(sign "$bad_id" "$bad_digest" -status NOT_GRADUATED)"
  out="$(cc_invoke itb itb-registrar "regulator itb" "$(ctor IssueDiploma "$bad_id" "$bad_digest")" "$(transient "$att")")" || true
  if ok_invoke "$out"; then
    record FAIL "3a. IssueDiploma with NOT_GRADUATED attestation" "was accepted"
  else
    record PASS "3a. NOT_GRADUATED attestation rejected" "$(printf '%s' "$out" | grep -o 'E_[A-Z_]*' | head -1)"
  fi

  # positive
  CHALLENGE="$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
  att="$(sign "$DIPLOMA_ID" "$DIGEST" -challenge "$CHALLENGE")"
  if out="$(invoke_retry 3 itb itb-registrar "regulator itb" "$(ctor IssueDiploma "$DIPLOMA_ID" "$DIGEST")" "$(transient "$att")")"; then
    record PASS "3. IssueDiploma $DIPLOMA_ID" "attestation verified by the endorsing chaincode"
  else
    record FAIL "3. IssueDiploma $DIPLOMA_ID"; show "$out"; ATT_OK=0
  fi

  # negative: replaying the same challenge for another diploma must fail
  if [ "$ATT_OK" = 1 ]; then
    r_id="$DIPLOMA_ID-replay"
    r_digest="$(printf 'smoke-replay-%s' "$r_id" | sha256)"
    att="$(sign "$r_id" "$r_digest" -challenge "$CHALLENGE" -nim 13520002)"
    out="$(cc_invoke itb itb-registrar "regulator itb" "$(ctor IssueDiploma "$r_id" "$r_digest")" "$(transient "$att")")" || true
    if ok_invoke "$out"; then
      record FAIL "3b. replayed challenge" "second issuance with the same challenge was accepted"
    else
      record PASS "3b. replayed challenge rejected" "$(printf '%s' "$out" | grep -o 'E_[A-Z_]*' | head -1)"
    fi
  fi
fi

# ------------------------------------------------------ 4. VerifyDiploma ----
if [ "$ATT_OK" = 1 ]; then
  res="$(cc_query itb itb-reader "$(ctor VerifyDiploma ITBMSP "$DIPLOMA_ID" "$DIGEST")" || true)"
  if printf '%s' "$res" | grep -Eq '"found": *true' && printf '%s' "$res" | grep -Eq '"documentMatch": *true' \
     && printf '%s' "$res" | grep -q ACTIVE; then
    record PASS "4. VerifyDiploma (matching digest)" "found, documentMatch, ACTIVE"
  else
    record FAIL "4. VerifyDiploma (matching digest)"; show "$res"
  fi
  other="$(printf 'tampered' | sha256)"
  res="$(cc_query itb itb-reader "$(ctor VerifyDiploma ITBMSP "$DIPLOMA_ID" "$other")" || true)"
  if printf '%s' "$res" | grep -Eq '"documentMatch": *false'; then
    record PASS "4b. VerifyDiploma (tampered digest)" "documentMatch=false"
  else
    record FAIL "4b. VerifyDiploma (tampered digest)"; show "$res"
  fi

  # -------------------------------------------------- 5. RevokeDiploma ------
  if out="$(invoke_retry 3 itb itb-issuerAdmin "regulator itb" "$(ctor RevokeDiploma "$DIPLOMA_ID" ADMIN_ERROR)")"; then
    res="$(cc_query itb itb-reader "$(ctor VerifyDiploma ITBMSP "$DIPLOMA_ID" "$DIGEST")" || true)"
    if printf '%s' "$res" | grep -q REVOKED; then
      record PASS "5. RevokeDiploma $DIPLOMA_ID" "VerifyDiploma now reports REVOKED"
    else
      record FAIL "5. RevokeDiploma $DIPLOMA_ID" "status not REVOKED after commit"; show "$res"
    fi
  else
    record FAIL "5. RevokeDiploma $DIPLOMA_ID"; show "$out"
  fi
fi

# ----------------------------------------------------- 6. failure drill -----
# Governance write used by the drill: re-assert UnivBMSP enabled (idempotent).
drill_ctor="$(ctor SetIssuerEnabled UnivBMSP true)"
if [ "$RUN_DRILL" = 1 ]; then
  log "failure drill (NFR-06)"
  if ! cc_query itb itb-reader "$(ctor ReadIssuer UnivBMSP)" >/dev/null 2>&1; then
    record SKIP "6. failure drill" "UnivBMSP issuer is not registered (step 1 failed)"
  else
    # A. one orderer down: 2 of 3 Raft nodes remain, so writes continue.
    docker stop orderer0.univb.local >/dev/null
    if out="$(invoke_retry 4 regulator regulator-governanceAdmin "regulator itb" "$drill_ctor")"; then
      record PASS "6a. write with orderer0.univb.local stopped" "Raft quorum 2/3"
    else
      record FAIL "6a. write with orderer0.univb.local stopped"; show "$out"
    fi
    docker start orderer0.univb.local >/dev/null
    sleep 5

    # B. Regulator peer down: the endorsement policy needs it, so writes fail;
    #    reads served by the ITB peer continue. Connect through the ITB peer.
    docker stop peer0.regulator.local >/dev/null
    out="$(CLI_VIA=itb cc_invoke regulator regulator-governanceAdmin "regulator itb" "$drill_ctor")" || true
    if ok_invoke "$out"; then
      record FAIL "6b. write with Regulator peer stopped" "unexpectedly succeeded"
    else
      record PASS "6b. write with Regulator peer stopped fails" "no Regulator endorsement available"
    fi
    out="$(CLI_VIA=itb cc_invoke regulator regulator-governanceAdmin "itb" "$drill_ctor")" || true
    if ok_invoke "$out"; then
      record FAIL "6c. write endorsed only by ITB" "policy did not require the Regulator"
    else
      record PASS "6c. write endorsed only by ITB is rejected" "$(printf '%s' "$out" | grep -oE 'ENDORSEMENT_POLICY_FAILURE|E_[A-Z_]+' | head -1)"
    fi
    if res="$(cc_query itb itb-reader "$(ctor ReadIssuer ITBMSP)")" && printf '%s' "$res" | grep -q ITBMSP; then
      record PASS "6d. read with Regulator peer stopped" "served by peer0.itb.local"
    else
      record FAIL "6d. read with Regulator peer stopped"; show "${res:-}"
    fi

    # C. restart and confirm writes work again.
    docker start peer0.regulator.local >/dev/null
    if out="$(invoke_retry 12 regulator regulator-governanceAdmin "regulator itb" "$drill_ctor")"; then
      record PASS "6e. write after restarting the Regulator peer"
    else
      record FAIL "6e. write after restarting the Regulator peer"; show "$out"
    fi
  fi
else
  record SKIP "6. failure drill" "--no-drill"
fi

# ----------------------------------------------------------------- summary --
printf '\n=== smoke summary: %d passed, %d failed, %d skipped ===\n%s' "$PASS" "$FAIL" "$SKIP" "$RESULTS" >&2
[ "$FAIL" -eq 0 ]
