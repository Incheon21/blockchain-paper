#!/usr/bin/env bash
# NATIVE DEMO (no Docker, no Keycloak, no PostgreSQL). Runs the REAL siakad-mock, oracle and backend
# (simulated in-memory ledger, FABRIC_MOCK=1, DEV_AUTH=1) plus the Vite dev server as plain processes.
#
#   scripts/demo-native.sh start|stop|status|logs [service]|oracle-stop|oracle-start|reset|ledger [id]
#   (normally through make: make demo-native, demo-native-stop, demo-native-status, ...)
#
# Needs only Go (version of backend/go.mod) and Node 20.19+. Works with the bash 3.2 of macOS: no
# associative arrays, no mapfile. DEMO ONLY: every key below is public. Never expose these ports.
set -u

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
STATE="$ROOT/.demo-native"
BIN="$STATE/bin"
LOGS="$STATE/logs"
PIDS="$STATE/pids"
ORACLE_DATA="$STATE/oracle-data"
SAMPLES="$ROOT/demo/samples"

# Services in start order. Ports are fixed on purpose: the frontend bundle and CORS rules name them.
SERVICES="siakad-mock oracle backend frontend"
PORT_siakad_mock=8091
PORT_oracle=8090
PORT_backend=8080
# 5173 unless it is taken: DEMO_FRONTEND_PORT=5180 make demo-native (remembered in .demo-native/frontend.port
# so status, stop and the other subcommands use the same port).
PORT_frontend="${DEMO_FRONTEND_PORT:-$(cat "$STATE/frontend.port" 2>/dev/null || echo 5173)}"

# DEV ONLY values, public in this repository.
SIAKAD_KEY="dev-siakad-key-native-not-a-secret"
ORACLE_KEY="dev-oracle-key-native-not-a-secret"

say() { printf '%s\n' "$*"; }
err() { printf '%s\n' "$*" >&2; }
die() { err "GAGAL: $*"; exit 1; }

port_of() { eval "printf '%s' \"\$PORT_$(printf '%s' "$1" | tr '-' '_')\""; }

# ---------- process helpers ----------

pidfile() { printf '%s/%s.pid' "$PIDS" "$1"; }
logfile() { printf '%s/%s.log' "$LOGS" "$1"; }

read_pid() { [ -f "$(pidfile "$1")" ] && cat "$(pidfile "$1")" 2>/dev/null; }

pid_alive() { [ -n "${1:-}" ] && kill -0 "$1" 2>/dev/null; }

# Substring the command line of the recorded pid must contain; protects against a reused PID.
expect_cmd() {
  case "$1" in
    siakad-mock) printf '%s' "$BIN/siakad-mock" ;;
    oracle) printf '%s' "$BIN/oracle" ;;
    backend) printf '%s' "$BIN/backend" ;;
    frontend) printf '%s' "vite" ;;
  esac
}

# Is the process recorded for the service alive and really ours?
is_ours() {
  local pid
  pid="$(read_pid "$1")"
  pid_alive "$pid" || return 1
  ps -p "$pid" -o command= 2>/dev/null | grep -qF -- "$(expect_cmd "$1")"
}

children_of() {
  if command -v pgrep >/dev/null 2>&1; then pgrep -P "$1" 2>/dev/null || true; fi
}

# Signal a process and its descendants (the Vite dev server may spawn helpers).
kill_tree() {
  local sig="$1" pid="$2" c
  for c in $(children_of "$pid"); do kill_tree "$sig" "$c"; done
  kill "-$sig" "$pid" 2>/dev/null || true
}

stop_service() {
  local svc="$1" pid i
  pid="$(read_pid "$svc")"
  if [ -z "$pid" ]; then return 0; fi
  if ! is_ours "$svc"; then
    say "  $svc: proses $pid sudah tidak ada (pid file dibersihkan)"
    rm -f "$(pidfile "$svc")"
    return 0
  fi
  kill_tree TERM "$pid"
  i=0
  while pid_alive "$pid" && [ "$i" -lt 50 ]; do sleep 0.2; i=$((i + 1)); done
  if pid_alive "$pid"; then kill_tree KILL "$pid"; sleep 0.3; fi
  rm -f "$(pidfile "$svc")"
  say "  $svc: dihentikan (pid $pid)"
}

stop_all() {
  local svc
  say "Menghentikan layanan demo native ..."
  for svc in frontend backend oracle siakad-mock; do stop_service "$svc"; done
}

# ---------- ports ----------

# Who listens on a TCP port? Prints "name (pid N)" or nothing.
port_holder() {
  local p="$1" line
  if command -v lsof >/dev/null 2>&1; then
    line="$(lsof -nP -iTCP:"$p" -sTCP:LISTEN 2>/dev/null | awk 'NR==2 {print $1 " (pid " $2 ")"}')"
    [ -n "$line" ] && { printf '%s' "$line"; return 0; }
  fi
  if command -v ss >/dev/null 2>&1; then
    line="$(ss -ltnpH "sport = :$p" 2>/dev/null | sed -n '1s/.*users:(("\([^"]*\)",pid=\([0-9]*\).*/\1 (pid \2)/p')"
    [ -n "$line" ] && { printf '%s' "$line"; return 0; }
  fi
  return 1
}

port_busy() {
  local p="$1"
  port_holder "$p" >/dev/null && return 0
  # last resort without lsof/ss: try to connect (bash /dev/tcp)
  ( exec 3<>"/dev/tcp/127.0.0.1/$p" ) 2>/dev/null && return 0
  return 1
}

# ---------- http ----------

http_ok() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsS -o /dev/null --max-time 3 "$1" 2>/dev/null
  else
    node -e 'fetch(process.argv[1],{signal:AbortSignal.timeout(3000)}).then(r=>process.exit(r.ok?0:1),()=>process.exit(1))' "$1"
  fi
}

health_url() {
  case "$1" in
    frontend) printf 'http://localhost:%s/' "$(port_of frontend)" ;;
    *) printf 'http://127.0.0.1:%s/healthz' "$(port_of "$1")" ;;
  esac
}

# wait_healthy service timeout_seconds
wait_healthy() {
  local svc="$1" limit="$2" i=0 n
  n=$((limit * 2))
  while [ "$i" -lt "$n" ]; do
    if ! is_ours "$svc"; then
      err ""
      err "GAGAL: $svc berhenti sebelum siap. 40 baris terakhir dari $(logfile "$svc"):"
      err "------------------------------------------------------------"
      tail -n 40 "$(logfile "$svc")" >&2 2>/dev/null || true
      err "------------------------------------------------------------"
      return 1
    fi
    http_ok "$(health_url "$svc")" && return 0
    sleep 0.5
    i=$((i + 1))
  done
  err ""
  err "GAGAL: $svc tidak menjawab $(health_url "$svc") dalam ${limit} detik. 40 baris terakhir dari $(logfile "$svc"):"
  err "------------------------------------------------------------"
  tail -n 40 "$(logfile "$svc")" >&2 2>/dev/null || true
  err "------------------------------------------------------------"
  return 1
}

# ---------- preflight ----------

# compare "A.B.C" >= "X.Y.Z" using awk (bash 3.2 safe)
semver_ge() {
  awk -v have="$1" -v want="$2" 'BEGIN {
    n = split(have, h, "."); m = split(want, w, ".");
    for (i = 1; i <= 3; i++) { a = (i <= n) ? h[i] + 0 : 0; b = (i <= m) ? w[i] + 0 : 0;
      if (a > b) exit 0; if (a < b) exit 1 }
    exit 0 }'
}

preflight() {
  local need_go have_go have_node
  command -v go >/dev/null 2>&1 || die "Go tidak ditemukan. Pasang Go $(go_required) atau lebih baru (https://go.dev/dl/)."
  need_go="$(go_required)"
  have_go="$(go env GOVERSION 2>/dev/null | sed 's/^go//' | sed 's/[^0-9.].*$//')"
  semver_ge "${have_go:-0}" "$need_go" || die "Go $have_go terlalu lama; go.mod meminta $need_go atau lebih baru."
  command -v node >/dev/null 2>&1 || die "Node.js tidak ditemukan. Pasang Node 20.19 atau lebih baru (https://nodejs.org/)."
  have_node="$(node -v | sed 's/^v//')"
  semver_ge "$have_node" "20.19.0" || die "Node $have_node terlalu lama; butuh 20.19 atau lebih baru."
  command -v npm >/dev/null 2>&1 || die "npm tidak ditemukan (ikut terpasang bersama Node.js)."
  say "preflight: go $have_go, node $have_node"
}

go_required() { awk '/^go /{print $2; exit}' "$ROOT/backend/go.mod"; }

check_ports_free() {
  local svc p holder bad=0
  for svc in $SERVICES; do
    is_ours "$svc" && continue
    p="$(port_of "$svc")"
    if port_busy "$p"; then
      holder="$(port_holder "$p" || true)"
      err "port $p (untuk $svc) sudah dipakai oleh: ${holder:-proses yang tidak dikenal (pasang lsof untuk melihat namanya)}"
      bad=1
    fi
  done
  if [ "$bad" -ne 0 ]; then
    err "Hentikan proses itu (atau jalankan make demo-native-stop bila itu sisa demo sebelumnya), lalu ulangi."
    exit 1
  fi
}

ensure_frontend_deps() {
  if [ -x "$ROOT/frontend/node_modules/.bin/vite" ]; then return 0; fi
  say "frontend/node_modules belum ada: menjalankan npm ci (butuh internet, sekali saja) ..."
  ( cd "$ROOT/frontend" && npm ci --no-audit --no-fund ) || die "npm ci gagal. Periksa koneksi internet lalu ulangi."
}

build_binaries() {
  mkdir -p "$BIN"
  say "Membangun program Go ke .demo-native/bin (pertama kali butuh internet untuk mengunduh modul) ..."
  ( cd "$ROOT/siakad-mock" && go build -trimpath -o "$BIN/siakad-mock" ./cmd/siakad-mock ) || die "build siakad-mock gagal"
  ( cd "$ROOT/oracle" && go build -trimpath -o "$BIN/oracle" ./cmd/oracle ) || die "build oracle gagal"
  ( cd "$ROOT/backend" && go build -trimpath -o "$BIN/backend" ./cmd/server && go build -trimpath -o "$BIN/demoseed" ./cmd/demoseed ) || die "build backend/demoseed gagal"
}

# ---------- starting services ----------

# launch NAME DIR COMMAND [ENV=VALUE ...]   (clean environment: only PATH, HOME and the listed variables)
launch() {
  local svc="$1" dir="$2" cmd="$3"
  shift 3
  mkdir -p "$PIDS" "$LOGS"
  : >"$(logfile "$svc")"
  # LAUNCH_ARGS (no spaces inside an argument) is set by the caller for one launch only
  ( cd "$dir" && exec nohup env -i PATH="$PATH" HOME="${HOME:-/tmp}" "$@" "$cmd" ${LAUNCH_ARGS:-} ) \
    </dev/null >>"$(logfile "$svc")" 2>&1 &
  echo $! >"$(pidfile "$svc")"
}

start_one() {
  local svc="$1"
  if is_ours "$svc"; then
    say "  $svc: sudah berjalan (pid $(read_pid "$svc"), port $(port_of "$svc"))"
    return 0
  fi
  rm -f "$(pidfile "$svc")"
  case "$svc" in
    siakad-mock)
      launch siakad-mock "$ROOT/siakad-mock" "$BIN/siakad-mock" \
        SIAKAD_API_KEY="$SIAKAD_KEY" SIAKAD_ADDR="127.0.0.1:8091" SIAKAD_DEMO_PANEL=1 \
        SIAKAD_SEED_FILE="$ROOT/siakad-mock/data/students.json"
      ;;
    oracle)
      mkdir -p "$ORACLE_DATA"
      launch oracle "$ROOT/oracle" "$BIN/oracle" \
        ORACLE_ADDR="127.0.0.1:8090" ORACLE_API_KEY="$ORACLE_KEY" \
        ORACLE_HOLDER_KEY="native-holder-hmac-key-0123456789" ORACLE_CLAIMS_KEY="native-claims-hmac-key-0123456789" \
        ORACLE_KEY_ID="oracle-key-1" ORACLE_ISSUERS="ITBMSP,UnivBMSP" ORACLE_DATA_DIR="$ORACLE_DATA" \
        SIAKAD_URL="http://127.0.0.1:8091" SIAKAD_API_KEY="$SIAKAD_KEY"
      ;;
    backend)
      launch backend "$ROOT/backend" "$BIN/backend" \
        FABRIC_MOCK=1 DEV_AUTH=1 DATABASE_URL= LISTEN_ADDR="127.0.0.1:8080" \
        ORACLE_URL="http://127.0.0.1:8090" ORACLE_API_KEY="$ORACLE_KEY" \
        KNOWN_ISSUER_MSPS="ITBMSP,UnivBMSP" FRONTEND_URL="http://localhost:$PORT_frontend" \
        CORS_ORIGINS="http://localhost:$PORT_frontend,http://127.0.0.1:$PORT_frontend" \
        RATE_LIMIT_PER_MINUTE=600 AUDIT_SALT="native-demo-audit-salt-not-a-secret" AUDIT_ANCHOR_INTERVAL=20s
      ;;
    frontend)
      # --bypass-lock: Vite 8 refuses a second dev server for the same project even on another port
      # (for example a leftover `npm run dev`). The ports were checked above, so that guard is redundant here.
      LAUNCH_ARGS="--bypass-lock" launch frontend "$ROOT/frontend" "$ROOT/frontend/node_modules/.bin/vite" \
        VITE_DEV_AUTH=1 VITE_PORT="$PORT_frontend" VITE_API_URL="http://localhost:8080/api/v1"
      ;;
  esac
  say "  $svc: dimulai (pid $(read_pid "$svc"), log $(logfile "$svc" | sed "s|^$ROOT/||"))"
}

cmd_start() {
  preflight
  mkdir -p "$STATE" "$LOGS" "$PIDS"
  printf '%s\n' "$PORT_frontend" >"$STATE/frontend.port"
  check_ports_free
  ensure_frontend_deps
  local svc all_running=1
  for svc in $SERVICES; do is_ours "$svc" || all_running=0; done
  if [ "$all_running" -eq 1 ] && [ -x "$BIN/backend" ]; then
    say "Semua layanan sudah berjalan; build dilewati."
  else
    build_binaries
  fi
  say "Memulai layanan ..."
  for svc in $SERVICES; do
    start_one "$svc"
    if ! wait_healthy "$svc" 60; then
      stop_all
      exit 1
    fi
    say "  $svc: siap ($(health_url "$svc"))"
  done
  seed || { err "Data contoh gagal dibuat. Layanan tetap berjalan; lihat pesan di atas. Mulai dari nol: make demo-native-reset"; exit 1; }
  banner
}

seed() {
  mkdir -p "$SAMPLES"
  say "Membuat data contoh (demoseed -dev-auth) ..."
  "$BIN/demoseed" -dev-auth -wait 60s \
    -backend "http://127.0.0.1:8080" -siakad "http://127.0.0.1:8091" -siakad-key "$SIAKAD_KEY" \
    -out "$SAMPLES" -frontend "http://localhost:$PORT_frontend"
}

banner() {
  cat <<EOF

==================================================================================
  DEMO NATIVE SIAP  (data fiktif; tanpa Docker, Keycloak, PostgreSQL)
  Ledger = SIMULASI di memori backend. Login = DEV_AUTH TANPA kata sandi.
==================================================================================
  Aplikasi (verifikasi publik, dasbor)   http://localhost:$PORT_frontend
  Panel SIAKAD (ubah status mahasiswa)   http://localhost:8091/demo
  Backend API (healthz)                  http://localhost:8080/healthz
  Oracle (kunci publik)                  http://localhost:8090/keys

  Akun demo: di halaman Masuk pilih salah satu (tanpa kata sandi)
  -----------------------------------------------------------------------------
  itb-registrar1     Registrar ITB : menerbitkan ijazah
  itb-admin1         Admin ITB     : cabut, ganti, hapus data
  univb-registrar1   Registrar UnivB
  univb-admin1       Admin UnivB
  regulator1         Regulator     : penerbit, kunci oracle, jejak audit + riwayat ledger
  student-2001       Mahasiswa Budi Santoso (13520001)
  student-2002       Mahasiswa Siti Rahmawati (13520002)
  student-2003       Mahasiswa Rizky Pratama (13518005)
  Verifikator tidak perlu akun.

  Berkas contoh untuk diunggah : demo/samples/  (baca demo/samples/README.txt)
  Log ledger                   : make demo-native-ledger ID=<nomor referensi>
  Status / log / berhenti      : make demo-native-status | demo-native-logs | demo-native-stop
  Ulang dari nol               : make demo-native-reset
==================================================================================
EOF
}

# ---------- other subcommands ----------

cmd_stop() {
  mkdir -p "$PIDS"
  stop_all
}

cmd_status() {
  local svc p state holder any=0
  say "Layanan demo native:"
  for svc in $SERVICES; do
    p="$(port_of "$svc")"
    if is_ours "$svc"; then
      any=1
      if http_ok "$(health_url "$svc")"; then state="sehat"; else state="berjalan tetapi TIDAK menjawab"; fi
      printf '  %-12s BERJALAN  pid %-7s port %-5s %s\n' "$svc" "$(read_pid "$svc")" "$p" "$state"
    else
      holder="$(port_holder "$p" || true)"
      if [ -n "$holder" ]; then
        printf '  %-12s BERHENTI   port %-5s DIPAKAI proses lain: %s\n' "$svc" "$p" "$holder"
      else
        printf '  %-12s BERHENTI   port %-5s bebas\n' "$svc" "$p"
      fi
    fi
  done
  if [ "$any" -eq 0 ]; then say "Tidak ada yang berjalan. Mulai dengan: make demo-native"; fi
  return 0
}

cmd_logs() {
  local svc="${1:-}" files="" s
  if [ -n "$svc" ]; then
    case " $SERVICES " in *" $svc "*) ;; *) die "layanan tidak dikenal: $svc (pilihan: $SERVICES)" ;; esac
    [ -f "$(logfile "$svc")" ] || die "belum ada log untuk $svc ($(logfile "$svc"))"
    exec tail -n 100 -F "$(logfile "$svc")"
  fi
  for s in $SERVICES; do [ -f "$(logfile "$s")" ] && files="$files $(logfile "$s")"; done
  [ -n "$files" ] || die "belum ada log. Jalankan make demo-native dulu."
  # shellcheck disable=SC2086
  exec tail -n 50 -F $files
}

cmd_oracle_stop() {
  is_ours oracle || { say "oracle tidak sedang berjalan"; return 0; }
  stop_service oracle
  say "Oracle berhenti: verifikasi ijazah ACTIVE kini menghasilkan INCONCLUSIVE. Nyalakan lagi: make demo-native-oracle-start"
}

cmd_oracle_start() {
  if is_ours backend || is_ours siakad-mock; then :; else die "layanan lain belum berjalan; jalankan make demo-native dulu."; fi
  if is_ours oracle; then say "oracle sudah berjalan"; return 0; fi
  if port_busy "$(port_of oracle)"; then die "port $(port_of oracle) dipakai: $(port_holder "$(port_of oracle)" || echo tidak dikenal)"; fi
  start_one oracle
  wait_healthy oracle 30 || exit 1
  say "  oracle: siap"
}

cmd_reset() {
  stop_all
  say "Menghapus status demo native (.demo-native/ dan berkas contoh; node_modules tidak disentuh) ..."
  rm -rf "$STATE"
  if [ -d "$SAMPLES" ]; then find "$SAMPLES" -mindepth 1 -maxdepth 1 ! -name .gitkeep -exec rm -rf {} +; fi
  cmd_start
}

main() {
  local sub="${1:-}"
  [ $# -gt 0 ] && shift
  case "$sub" in
    start) cmd_start ;;
    stop) cmd_stop ;;
    status) cmd_status ;;
    logs) cmd_logs "${1:-}" ;;
    oracle-stop | restart-oracle-stop) cmd_oracle_stop ;;
    oracle-start) cmd_oracle_start ;;
    reset) cmd_reset ;;
    ledger) exec sh "$ROOT/scripts/demo-native-ledger.sh" "$@" ;;
    *)
      err "usage: $0 start|stop|status|logs [service]|oracle-stop|oracle-start|reset|ledger [diplomaId]"
      exit 2
      ;;
  esac
}

main "$@"
