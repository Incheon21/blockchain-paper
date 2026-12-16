#!/usr/bin/env bash
# ONE-COMMAND DEMO on a REAL Hyperledger Fabric network, no Docker.
#
#   native-fabric/demo.sh start    Fabric (3 orgs, Raft orderer, chaincode) + SIAKAD + oracle + backend (real Gateway
#                                  client) + frontend + sample data. Idempotent: safe to run twice.
#   native-fabric/demo.sh stop     stop app processes and the Fabric network (ledger data is kept)
#   native-fabric/demo.sh reset    stop and delete the ledger and all state, then start from zero
#   native-fabric/demo.sh follow   live block feed (run it in a second terminal / on the second half of the screen)
#
# Through make: make demo-native-fabric | demo-native-fabric-stop | demo-native-fabric-reset | demo-native-fabric-follow
#
# Use `reset` for a clean run (about 1 minute): the backend store is in memory, so `stop` + `start` leaves old
# diplomas on the ledger that the fresh backend does not know.
# DEMO ONLY. Login is DEV_AUTH (passwordless personas) in front of a real ledger. The backend refuses to start
# unless it listens on loopback, so nothing here is reachable from another machine.
set -euo pipefail
# shellcheck source=lib.sh
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

FE_PID="$RUN_DIR/frontend.pid"
FE_PORT_FILE="$RUN_DIR/frontend.port"
SAMPLES="$REPO_DIR/demo/samples"
SIAKAD_KEY=dev-siakad-key-change-me

fe_alive() { [ -f "$FE_PID" ] && kill -0 "$(cat "$FE_PID")" 2>/dev/null && ps -p "$(cat "$FE_PID")" -o command= | grep -q vite; }
fe_port() { cat "$FE_PORT_FILE" 2>/dev/null || echo 5173; }

pick_port() {
  if fe_alive; then fe_port; return; fi
  local p=${DEMO_FRONTEND_PORT:-5173}
  if port_in_use "$p"; then
    [ -z "${DEMO_FRONTEND_PORT:-}" ] || die "port $p is busy (DEMO_FRONTEND_PORT)"
    p=5180
    port_in_use "$p" && die "ports 5173 and 5180 are both busy; set DEMO_FRONTEND_PORT"
    warn "port 5173 is busy, using $p for the frontend"
  fi
  echo "$p"
}

preflight() {
  local c
  for c in go node npm curl lsof; do command -v "$c" >/dev/null 2>&1 || die "$c not found in PATH"; done
  for p in 8080 8090 8091; do
    if port_in_use "$p" && ! proc_alive backend && ! proc_alive oracle && ! proc_alive siakad; then
      die "port $p is in use by another process (see: lsof -nP -iTCP:$p -sTCP:LISTEN)"
    fi
  done
}

cmd_start() {
  preflight
  local port; port="$(pick_port)"
  mkdir -p "$RUN_DIR"; echo "$port" >"$FE_PORT_FILE"

  log "1/5 Fabric network (first run downloads ~130 MB of binaries)"
  bash "$NF_DIR/fabric.sh" up
  log "2/5 chaincode"
  bash "$NF_DIR/fabric.sh" deploy
  T_DEPLOYED=$(date +%s)
  log "3/5 SIAKAD, oracle, backend (real Fabric Gateway client)"
  DEV_AUTH_DEMO=1 FRONTEND_PORT="$port" bash "$NF_DIR/app.sh" up

  log "4/5 frontend"
  if [ ! -x "$REPO_DIR/frontend/node_modules/.bin/vite" ]; then
    info "npm ci (once)"
    (cd "$REPO_DIR/frontend" && npm ci --no-audit --no-fund) || die "npm ci failed"
  fi
  if ! fe_alive; then
    ( cd "$REPO_DIR/frontend"
      VITE_DEV_AUTH=1 VITE_REAL_LEDGER=1 VITE_SIAKAD_DEMO_URL=http://localhost:8091 VITE_SIAKAD_DEMO_KEY="$SIAKAD_KEY" VITE_PORT="$port" VITE_API_URL="http://localhost:8080/api/v1" \
        nohup node_modules/.bin/vite --bypass-lock >>"$LOG_DIR/frontend.log" 2>&1 </dev/null &
      echo $! >"$FE_PID" )
  fi
  wait_for frontend 40 curl -fs -o /dev/null "http://localhost:$port/" || die "frontend did not start (see $LOG_DIR/frontend.log)"

  log "5/5 sample data (issues demo diplomas on the real ledger)"
  [ -x "$BIN_DIR/demoseed" ] && [ -z "$(find "$REPO_DIR/backend/cmd/demoseed" -name '*.go' -newer "$BIN_DIR/demoseed" | head -1)" ] \
    || (cd "$REPO_DIR/backend" && go build -o "$BIN_DIR/demoseed" ./cmd/demoseed) || die "demoseed build failed"
  mkdir -p "$SAMPLES"
  # Right after a fresh deploy the peers' gossip view is still settling (about 15 s): the first endorsement can
  # fail with E_UPSTREAM_UNAVAILABLE. Wait, and if the seed still fails restart the backend (empty in-memory
  # store, so nothing half-issued is left behind) and try again.
  local waited=$(( $(date +%s) - T_DEPLOYED ))
  [ "$waited" -ge 25 ] || { info "waiting $((25 - waited)) s for the peers' gossip to settle"; sleep $((25 - waited)); }
  local attempt
  for attempt in 1 2 3; do
    if "$BIN_DIR/demoseed" -dev-auth -wait 60s -backend http://127.0.0.1:8080 -siakad http://127.0.0.1:8091 \
         -siakad-key "$SIAKAD_KEY" -out "$SAMPLES" -frontend "http://localhost:$port"; then break; fi
    [ "$attempt" -lt 3 ] || die "seeding failed 3 times (see $LOG_DIR/backend.log). Start from zero: make demo-native-fabric-reset"
    warn "seed attempt $attempt failed; restarting the backend and retrying in 15 s"
    sleep 15
    bash "$NF_DIR/app.sh" down; DEV_AUTH_DEMO=1 FRONTEND_PORT="$port" bash "$NF_DIR/app.sh" up
  done
  banner "$port"
}

banner() {
  cat <<EOF

==================================================================================
  DEMO SIAP: REAL Hyperledger Fabric 2.5 (3 org, Raft, chaincode), tanpa Docker
  Login = DEV_AUTH tanpa kata sandi (hanya loopback). Data fiktif.
==================================================================================
  Aplikasi                      http://localhost:$1
  Panel SIAKAD (ubah status)    http://localhost:8091/demo
  Backend healthz               http://localhost:8080/healthz

  LOG BLOCKCHAIN (terminal kedua):   make demo-native-fabric-follow
     blok, tx id, pemanggil, fungsi, org endorser, kode validasi, event, langsung saat Anda menerbitkan/mencabut
  Lainnya:  make native-fabric-inspect ARGS="blocks 5" | "tx <txid>" | "state" | "history <id>" | "privacy-check"

  Akun (halaman Masuk): itb-registrar1, itb-admin1, univb-registrar1, univb-admin1, regulator1,
                        student-2001 (Budi), student-2002 (Siti), student-2003 (Rizky). Verifikator tanpa akun.
  Berkas contoh untuk diunggah: demo/samples/
  Berhenti: make demo-native-fabric-stop     Dari nol: make demo-native-fabric-reset
==================================================================================
EOF
}

cmd_stop() {
  if fe_alive; then kill "$(cat "$FE_PID")" 2>/dev/null || true; fi
  rm -f "$FE_PID"
  bash "$NF_DIR/app.sh" down || true
  bash "$NF_DIR/fabric.sh" down || true
  info "Ledger data is kept, but the backend store is in memory and is gone. For a clean demo run: make demo-native-fabric-reset"
}

cmd_reset() {
  cmd_stop
  bash "$NF_DIR/fabric.sh" reset
  rm -rf "$RUN_DIR/app"
  [ -d "$SAMPLES" ] && find "$SAMPLES" -mindepth 1 -maxdepth 1 ! -name .gitkeep -exec rm -rf {} + || true
  cmd_start
}

case "${1:-}" in
  start) cmd_start ;;
  stop) cmd_stop ;;
  reset) cmd_reset ;;
  follow) exec bash "$NF_DIR/inspect.sh" follow ;;
  *) sed -n '2,12p' "${BASH_SOURCE[0]}" ;;
esac
