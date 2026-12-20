#!/bin/sh
# riwayat ledger simulasi demo native.
#   sh scripts/demo-native-ledger.sh [diplomaId]      (atau make demo-native-ledger ID=<diplomaId>)
set -eu
root="$(cd "$(dirname "$0")/.." && pwd)"
command -v node >/dev/null 2>&1 || {
  echo "node not found. Install Node 20.19 or newer." >&2; exit 1
}
exec node "$root/scripts/demo-native-ledger.mjs" "$@"
