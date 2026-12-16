#!/usr/bin/env bash
# Register the oracle's public key(s) on the ledger for an issuer, as the Regulator
# (identity regulator-governanceAdmin, endorsed by the Regulator and the issuer's peers).
# The keys come from the running oracle's GET /keys; also registers the issuer if needed.
#
# Usage: native-fabric/register-oracle-key.sh [issuerMSP ...]      (default: ITBMSP UnivBMSP)
#   ORACLE_URL  oracle base URL (default http://localhost:8090)
set -euo pipefail
# shellcheck source=lib.sh
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

ORACLE_URL="${ORACLE_URL:-http://localhost:8090}"
[ $# -gt 0 ] || set -- ITBMSP UnivBMSP
for o in $ORGS; do proc_alive "peer-$o" || die "peer-$o is not running. Run: make native-fabric-up"; done

keys="$(curl -fsS "$ORACLE_URL/keys")" || die "cannot read $ORACLE_URL/keys (is the oracle running? set ORACLE_URL)"
pairs="$(printf '%s' "$keys" | sed 's/},{/}\n{/g' | sed -n 's/.*"keyId":"\([^"]*\)".*"publicKey":"\([^"]*\)".*/\1 \2/p')"
[ -n "$pairs" ] || die "no keys in the oracle's answer: $keys"

for msp in "$@"; do
  org="$(org_of_msp "$msp")"
  if ! cc_query regulator regulator-governanceAdmin "$(ctor ReadIssuer "$msp")" 2>&1 | grep -q '"mspId"'; then
    log "registering issuer $msp"
    cc_invoke regulator regulator-governanceAdmin "regulator $org" "$(ctor RegisterIssuer "$msp")" >/dev/null \
      || die "RegisterIssuer $msp failed"
  fi
  while read -r keyid pub; do
    [ -n "$keyid" ] || continue
    if cc_query regulator regulator-governanceAdmin "$(ctor ReadOracleKeys "$msp")" 2>&1 | grep -q "\"$keyid\""; then
      info "$msp: oracle key $keyid is already registered"
      continue
    fi
    log "registering oracle key $keyid for $msp (Regulator governanceAdmin)"
    out="$(cc_invoke regulator regulator-governanceAdmin "regulator $org" "$(ctor RegisterOracleKey "$msp" "$keyid" "$pub")")" \
      || { printf '%s\n' "$out" | sed 's/^/    /' >&2; die "RegisterOracleKey $msp/$keyid failed"; }
    info "registered; check: make native-fabric-inspect ARGS=blocks"
  done <<< "$pairs"
done
