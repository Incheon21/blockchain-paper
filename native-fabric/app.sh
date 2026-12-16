#!/usr/bin/env bash
# Run the off-chain services of the demo as native processes next to the native Fabric network:
# siakad-mock (8091), the real oracle (8090), the throwaway JWKS/token helper (8180) and the Go backend (8080).
# The backend uses the REAL Fabric Gateway client (FABRIC_MOCK unset) against native-fabric/run/organizations.
#
#   app.sh up      build, start, wait for health, register the oracle key on the ledger (as the Regulator)
#   app.sh down    stop exactly the processes started here
#   app.sh status
#   app.sh token <role> [msp] [nim]   print a test bearer token (roles: regulator-admin institution-registrar institution-admin student)
set -euo pipefail
# shellcheck source=lib.sh
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

APP_RUN="$RUN_DIR/app"
SVC="siakad oracle tokens backend"
SIAKAD_KEY=dev-siakad-key-change-me
build() { # NAME DIR PKG
  if [ ! -x "$BIN_DIR/$1" ] || [ -n "$(find "$REPO_DIR/$2" -name '*.go' -newer "$BIN_DIR/$1" 2>/dev/null | head -1)" ]; then
    log "building $1"
    (cd "$REPO_DIR/$2" && go build -o "$BIN_DIR/$1" "$3") || die "build of $1 failed"
  fi
}
http_ok() { curl -fs -o /dev/null "$1"; }

cmd_up() {
  proc_alive peer-itb || die "the Fabric network is not running. Run: make native-fabric-up && make native-fabric-deploy"
  mkdir -p "$APP_RUN" "$LOG_DIR" "$PID_DIR"
  build siakad-mock siakad-mock ./cmd/siakad-mock
  build oracle oracle ./cmd/oracle
  build backend backend ./cmd/server
  build tokens native-fabric/tools/tokens .
  start_proc siakad SIAKAD_API_KEY="$SIAKAD_KEY" SIAKAD_ADDR=127.0.0.1:8091 SIAKAD_SEED_FILE="$REPO_DIR/siakad-mock/data/students.json" GOMEMLIMIT=64MiB \
    -- "$BIN_DIR/siakad-mock"
  start_proc oracle ORACLE_ADDR=127.0.0.1:8090 ORACLE_API_KEY=dev-oracle-api-key-change-me \
    ORACLE_HOLDER_KEY=dev-holder-hmac-key-change-me ORACLE_CLAIMS_KEY=dev-claims-hmac-key-change-me ORACLE_KEY_ID=oracle-key-1 \
    ORACLE_DATA_DIR="$APP_RUN/oracle" SIAKAD_URL=http://127.0.0.1:8091 SIAKAD_API_KEY="$SIAKAD_KEY" GOMEMLIMIT=64MiB \
    -- "$BIN_DIR/oracle"
  start_proc tokens GOMEMLIMIT=32MiB -- "$BIN_DIR/tokens" serve -addr 127.0.0.1:8180 -key "$APP_RUN/tokens.key"
  wait_for siakad 20 http_ok http://127.0.0.1:8091/healthz || warn "siakad-mock health not confirmed (see $LOG_DIR/siakad.log)"
  wait_for oracle 20 http_ok http://127.0.0.1:8090/healthz || die "oracle did not become healthy (see $LOG_DIR/oracle.log)"
  wait_for tokens 20 http_ok http://127.0.0.1:8180/jwks || die "token helper did not start"
  ORACLE_URL=http://127.0.0.1:8090 bash "$NF_DIR/register-oracle-key.sh" ITBMSP UnivBMSP
  # shellcheck disable=SC1091
  ( set -a; . "$NF_DIR/backend.env.example"; set +a
    export LISTEN_ADDR=127.0.0.1:8080
    cd "$REPO_DIR/backend"
    start_proc backend GOMEMLIMIT=192MiB -- "$BIN_DIR/backend" )
  wait_for backend 30 http_ok http://127.0.0.1:8080/healthz || die "backend did not become healthy (see $LOG_DIR/backend.log)"
  cat >&2 <<DONE

==> app services are up (native processes)
    siakad-mock http://localhost:8091   oracle http://localhost:8090   backend http://localhost:8080   token helper http://localhost:8180/jwks
    backend log   $LOG_DIR/backend.log        (real Fabric Gateway client, channel $CHANNEL)
    test tokens   bash native-fabric/app.sh token institution-registrar ITBMSP
DONE
}

cmd_down() {
  local n
  for n in backend tokens oracle siakad; do stop_proc "$n"; info "stopped $n"; done
}

cmd_status() { mem_report; }

cmd_token() {
  local role=${1:?usage: app.sh token <role> [msp] [nim]}
  [ -x "$BIN_DIR/tokens" ] || build tokens native-fabric/tools/tokens .
  "$BIN_DIR/tokens" mint -key "$APP_RUN/tokens.key" -role "$role" ${2:+-msp "$2"} ${3:+-nim "$3"}
}

case "${1:-}" in
  up) cmd_up ;;
  down) cmd_down ;;
  status) cmd_status ;;
  token) shift; cmd_token "$@" ;;
  *) sed -n '2,11p' "${BASH_SOURCE[0]}" ;;
esac
