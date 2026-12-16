#!/bin/sh
# Prints the simulated ledger history, audit anchors and audit-chain verification of the native demo.
#   sh scripts/demo-native-ledger.sh [diplomaId]      (or: make demo-native-ledger ID=<diplomaId>)
# Needs only Node 20+ (no jq, no curl).
set -eu
root="$(cd "$(dirname "$0")/.." && pwd)"
command -v node >/dev/null 2>&1 || { echo "node not found. Install Node 20.19 or newer." >&2; exit 1; }
exec node "$root/scripts/demo-native-ledger.mjs" "$@"
