# shellcheck shell=bash
# helper bareng, di-source aja jangan dijalanin. aman buat bash 3.2 bawaan macos.
# konstanta per org ngambil dari network/scripts/lib.sh, yang butuh docker diganti proses native

NF_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC1091
. "$NF_DIR/../network/scripts/lib.sh" # NET_DIR, REPO_DIR, CHANNEL, CC_*, helper *_of, ctor

BIN_DIR="$NF_DIR/bin"
RUN_DIR="${NATIVE_RUN_DIR:-$NF_DIR/run}"
ORG_DIR="$RUN_DIR/organizations"
CFG_DIR="$RUN_DIR/config"
LOG_DIR="$RUN_DIR/logs"
PID_DIR="$RUN_DIR/pids"
DATA_DIR="$RUN_DIR/data"
ART_DIR="$RUN_DIR/channel-artifacts"
CC_ENV_FILE="$RUN_DIR/cc.env"
TMP_DIR="$RUN_DIR/tmp"

# shellcheck disable=SC1091
set -a
. "$NF_DIR/versions.env"
set +a

# 1 = satu orderer punya itb, 3 = satu per org (makan ram lebih)
ORDERERS="${ORDERERS:-$(cat "$RUN_DIR/orderers" 2>/dev/null || echo 1)}" # nginget pilihan pas `up`
case "$ORDERERS" in 1 | 3) ;; *) die "ORDERERS must be 1 or 3 (got '$ORDERERS')" ;; esac
orderer_orgs() { if [ "$ORDERERS" = 3 ]; then echo "itb regulator univb"; else echo "itb"; fi; }

# port
cc_port() { case $1 in itb) echo 9991 ;; regulator) echo 9992 ;; univb) echo 9993 ;; *) die "unknown org '$1'" ;; esac; }
ca_ops_port() { case $1 in itb) echo 7454 ;; regulator) echo 8454 ;; univb) echo 9454 ;; esac; }
peer_ops_port() { case $1 in itb) echo 7455 ;; regulator) echo 8455 ;; univb) echo 9455 ;; esac; }
ord_ops_port() { case $1 in itb) echo 7456 ;; regulator) echo 8456 ;; univb) echo 9456 ;; esac; }
peer_cc_listen_port() { case $1 in itb) echo 7052 ;; regulator) echo 8052 ;; univb) echo 9052 ;; esac; }
all_ports() {
  local o
  for o in $ORGS; do echo "$(peer_port "$o") $(peer_cc_listen_port "$o") $(ca_port "$o") $(ca_ops_port "$o") $(peer_ops_port "$o") $(cc_port "$o")"; done
  for o in $(orderer_orgs); do echo "$(orderer_port "$o") $(admin_port "$o") $(ord_ops_port "$o")"; done
}

peer_dir() { echo "$ORG_DIR/peerOrganizations/$(domain_of "$1")/peers/peer0.$(domain_of "$1")"; }
orderer_dir() { echo "$ORG_DIR/peerOrganizations/$(domain_of "$1")/orderers/orderer0.$(domain_of "$1")"; }
user_dir() { echo "$ORG_DIR/peerOrganizations/$(domain_of "$1")/users/$2"; }
data_pid_of() { echo "$PID_DIR/$1.pid"; }

# proses. yang boleh dimatiin cuma pid di $PID_DIR yang emang binary kita
proc_alive() { # NAMA
  local f pid
  f="$(data_pid_of "$1")"
  [ -f "$f" ] || return 1
  pid="$(cat "$f")"
  kill -0 "$pid" 2>/dev/null || return 1
  ps -p "$pid" -o command= 2>/dev/null | grep -q "$BIN_DIR/"
}

start_proc() { # NAMA ENV... -- CMD ARGS...   (log: $LOG_DIR/NAMA.log)
  local name=$1; shift
  local envs=()
  while [ "$1" != "--" ]; do
    envs+=("$1"); shift
  done
  shift
  if proc_alive "$name"; then
    info "$name already running (pid $(cat "$(data_pid_of "$name")"))"; return 0
  fi
  mkdir -p "$LOG_DIR" "$PID_DIR"
  env "${envs[@]}" nohup "$@" >>"$LOG_DIR/$name.log" 2>&1 </dev/null &
  echo $! >"$(data_pid_of "$name")"
  disown 2>/dev/null || true
  sleep 0.3
  proc_alive "$name" || {
    tail -5 "$LOG_DIR/$name.log" >&2
    die "$name exited immediately (see $LOG_DIR/$name.log)"
  }
}

stop_proc() { # NAMA
  local f pid i
  f="$(data_pid_of "$1")"
  [ -f "$f" ] || return 0
  pid="$(cat "$f")"
  if proc_alive "$1"; then
    kill "$pid" 2>/dev/null || true
    i=0
    while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 40 ]; do
      sleep 0.25
      i=$((i + 1))
    done
    kill -0 "$pid" 2>/dev/null && { kill -9 "$pid" 2>/dev/null || true; }
  fi
  rm -f "$f"
}

recorded_procs() { [ -d "$PID_DIR" ] && ls "$PID_DIR" 2>/dev/null | sed 's/\.pid$//' || true; }

wait_for() { # KETERANGAN PERCOBAAN COMMAND...   (jeda 1 detik)
  local desc=$1 tries=$2 i=0; shift 2
  until "$@" >/dev/null 2>&1; do
    i=$((i + 1))
    [ "$i" -le "$tries" ] || return 1
    sleep 1
  done
}

port_in_use() { lsof -nP -iTCP:"$1" -sTCP:LISTEN >/dev/null 2>&1; }

# cli_as ORG USER COMMAND...   jalanin binary fabric jadi USER ke peer org itu (atau peer CLI_VIA)
cli_as() {
  local org=$1 user=$2 via cmd
  shift 2
  via="${CLI_VIA:-$org}"
  cmd=$1; shift
  FABRIC_CFG_PATH="$CFG_DIR" FABRIC_LOGGING_SPEC="${CLI_LOGGING:-warning}" \
    CORE_PEER_LOCALMSPID="$(msp_of "$org")" \
    CORE_PEER_ADDRESS="localhost:$(peer_port "$via")" \
    CORE_PEER_TLS_ENABLED=true \
    CORE_PEER_TLS_ROOTCERT_FILE="$(peer_dir "$via")/tls/ca.crt" \
    CORE_PEER_MSPCONFIGPATH="$(user_dir "$org" "$user")/msp" \
    "$BIN_DIR/$cmd" "$@"
}
cli_exec() {
  local c=$1; shift
  "$BIN_DIR/$c" "$@"
}

orderer_flags() { # ORG (yang punya orderer, defaultnya itb)
  local o=${1:-itb}
  case " $(orderer_orgs) " in *" $o "*) ;; *) o=itb ;; esac
  printf '%s\n' -o "localhost:$(orderer_port "$o")" --ordererTLSHostnameOverride "orderer0.$(domain_of "$o")" --tls \
    --cafile "$(orderer_dir "$o")/tls/ca.crt"
}

peer_conn_flags() { # ORG...
  local o
  for o in "$@"; do
    printf '%s\n' --peerAddresses "localhost:$(peer_port "$o")" --tlsRootCertFiles "$(peer_dir "$o")/tls/ca.crt"
  done
}

osnadmin() { # ORG ARGS...   (ORG harus punya orderer)
  local org=$1
  shift
  "$BIN_DIR/osnadmin" channel "$@" -o "localhost:$(admin_port "$org")" \
    --ca-file "$ORG_DIR/tls-ca-bundle.pem" \
    --client-cert "$(orderer_dir "$org")/tls/server.crt" \
    --client-key "$(orderer_dir "$org")/tls/server.key"
}

# cc_invoke ORG USER "ORG_ENDORSER" CTOR_JSON [TRANSIENT_JSON]
cc_invoke() {
  local org=$1 user=$2 endorsers=$3 ctor=$4 transient=${5:-}
  local -a args=()
  local line
  while IFS= read -r line; do args+=("$line"); done < <(orderer_flags itb)
  # shellcheck disable=SC2086
  while IFS= read -r line; do args+=("$line"); done < <(peer_conn_flags $endorsers)
  if [ -n "$transient" ]; then args+=(--transient "$transient"); fi
  CLI_LOGGING=info cli_as "$org" "$user" peer chaincode invoke --waitForEvent --waitForEventTimeout 60s "${args[@]}" -C "$CHANNEL" -n "$CC_NAME" -c "$ctor" 2>&1
}

cc_query() { # ORG USER CTOR_JSON
  cli_as "$1" "$2" peer chaincode query -C "$CHANNEL" -n "$CC_NAME" -c "$3" 2>&1
}

# memori asli dalam mb, termasuk yang dikompres macos (angka rss di ps suka kekecilan)
footprint_mb() { # PID
  footprint -p "$1" 2>/dev/null | awk '/phys_footprint:/ { v=$2; u=$3; if (u=="KB") v=v/1024; else if (u=="GB") v=v*1024; printf "%d", v+0.5; found=1 } END { if (!found) printf "-1" }'
}

mem_report() { # memori tiap proses plus totalnya
  local n pid trss=0 tfp=0 rss fp
  printf '%-18s %9s %12s  %s\n' PROCESS 'RSS(MB)' 'FOOTPRINT(MB)' PID
  for n in $(recorded_procs); do
    proc_alive "$n" || continue
    pid="$(cat "$(data_pid_of "$n")")"
    rss="$(($(ps -p "$pid" -o rss= | tr -d ' ') / 1024))"
    fp="$(footprint_mb "$pid")"
    printf '%-18s %9s %12s  %s\n' "$n" "$rss" "$fp" "$pid"
    trss=$((trss + rss))
    [ "$fp" -ge 0 ] && tfp=$((tfp + fp))
  done
  printf '%-18s %9s %12s\n' TOTAL "$trss" "$tfp"
}
