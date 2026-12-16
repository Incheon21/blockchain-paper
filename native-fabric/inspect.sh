#!/usr/bin/env bash
# Inspect the REAL ledger of the native Fabric network, the way Fabric engineers do.
#
#   inspect.sh info                    channel height, current and previous block hash (peer channel getinfo)
#   inspect.sh blocks [N]              last N blocks (default 5): tx id, time, caller MSP/role, function and args,
#                                      endorsing MSPs, validation code (VALID, MVCC_READ_CONFLICT, ...), read/write set
#   inspect.sh block N                 one block fetched with `peer channel fetch` and decoded with configtxlator (raw JSON)
#   inspect.sh tx <txid>               one transaction: block, validation code, read/write set, event
#   inspect.sh follow [N]              live: print every new block as it commits (replays the last N, default 0)
#   inspect.sh events [N]              chaincode events of the last N blocks (default 50)
#   inspect.sh state <diplomaId> [MSP] current world-state record (ReadDiploma; MSP default ITBMSP, then UnivBMSP)
#   inspect.sh history <diplomaId> [MSP]   key history (GetDiplomaHistory)
#   inspect.sh logs [peer|orderer|cc|ca|all] [org] [-n N] [-g PATTERN] [-f]   component logs (real files)
#   inspect.sh commits                 'Committed block' lines of all peers (and endorsement lines of the chaincode)
#   inspect.sh privacy-check [--term STRING]...   no personal data in blocks or world state; private data only as hashes
#
# Environment: INSPECT_PEER_ORG (default itb) selects the peer that is queried.
set -euo pipefail
# shellcheck source=lib.sh
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

READER_ORG="${INSPECT_PEER_ORG:-itb}"
READER_USER="${INSPECT_USER:-itb-reader}"
LEDGER="$BIN_DIR/ledger"
if [ -t 1 ]; then COLOR=true; else COLOR=false; fi
[ -z "${NO_COLOR:-}" ] || COLOR=false

need_net() { proc_alive "peer-$READER_ORG" || die "peer-$READER_ORG is not running. Run: make native-fabric-up"; }

build_ledger() {
  if [ ! -x "$LEDGER" ] || [ "$NF_DIR/tools/ledger/main.go" -nt "$LEDGER" ]; then
    command -v go >/dev/null || die "Go is needed once to build the ledger decoder (native-fabric/tools/ledger)"
    (cd "$NF_DIR/tools/ledger" && go build -o "$LEDGER" .) || die "cannot build native-fabric/tools/ledger"
  fi
}

# L <subcommand> [args]: run the ledger decoder against the reader peer
L() {
  local sub=$1; shift
  build_ledger
  local u d
  u="$(user_dir "$READER_ORG" "$READER_USER")"
  d="$(peer_dir "$READER_ORG")"
  local key; key="$(ls "$u"/msp/keystore/*_sk | head -n 1)"
  "$LEDGER" "$sub" -peer "localhost:$(peer_port "$READER_ORG")" -tls-ca "$d/tls/ca.crt" -cert "$u/msp/signcerts/cert.pem" \
    -key "$key" -mspid "$(msp_of "$READER_ORG")" -channel "$CHANNEL" -color="$COLOR" "$@"
}

pretty() { build_ledger; "$LEDGER" pretty; }
hdr() { printf '\n== %s\n' "$*"; }

cmd_info() {
  need_net
  hdr "peer channel getinfo -c $CHANNEL   (peer0.$(domain_of "$READER_ORG"))"
  cli_as "$READER_ORG" "$READER_USER" peer channel getinfo -c "$CHANNEL" 2>&1 | sed 's/^.*Blockchain info: /Blockchain info: /'
  L height
}

cmd_blocks() { need_net; L blocks -last "${1:-5}"; }

cmd_block() { # N : peer channel fetch + configtxlator proto_decode
  need_net
  local n=${1:?usage: inspect.sh block N}
  mkdir -p "$TMP_DIR"
  local f="$TMP_DIR/block_$n.pb"
  local -a oflags=()
  local line
  while IFS= read -r line; do oflags+=("$line"); done < <(orderer_flags itb)
  cli_as "$READER_ORG" "$READER_USER" peer channel fetch "$n" "$f" -c "$CHANNEL" "${oflags[@]}" >/dev/null 2>&1 \
    || die "peer channel fetch $n failed (does block $n exist? run: inspect.sh info)"
  hdr "block $n: $(wc -c < "$f" | tr -d ' ') bytes fetched with 'peer channel fetch', decoded by configtxlator proto_decode"
  "$BIN_DIR/configtxlator" proto_decode --input "$f" --type common.Block --output "$f.json" || die "configtxlator failed"
  pretty < "$f.json" | sed -n '1,400p'
  info "(raw file: $f)"
}

cmd_tx() { need_net; L tx -id "${1:?usage: inspect.sh tx <txid>}"; }
cmd_follow() { need_net; L follow -replay "${1:-0}"; }
cmd_events() { need_net; L events -last "${1:-50}"; }

issuer_args() { # ID [MSP] -> prints "MSP"
  printf '%s' "${2:-ITBMSP}"
}

cmd_state() {
  need_net
  local id=${1:?usage: inspect.sh state <diplomaId> [issuerMSP]} msp out
  for msp in ${2:-ITBMSP UnivBMSP}; do
    if out="$(cc_query "$READER_ORG" "$READER_USER" "$(ctor ReadDiploma "$msp" "$id")")" && printf '%s' "$out" | grep -q '"diplomaId"'; then
      hdr "world state: ReadDiploma($msp, $id) on peer0.$(domain_of "$READER_ORG")"
      printf '%s\n' "$out" | pretty
      return 0
    fi
  done
  die "diploma '$id' not found in the world state (try: inspect.sh blocks)"
}

cmd_history() {
  need_net
  local id=${1:?usage: inspect.sh history <diplomaId> [issuerMSP]} msp out
  for msp in ${2:-ITBMSP UnivBMSP}; do
    if out="$(cc_query "$READER_ORG" "$READER_USER" "$(ctor GetDiplomaHistory "$msp" "$id")")" && printf '%s' "$out" | grep -q '"txId"'; then
      hdr "key history: GetDiplomaHistory($msp, $id)  (each txId can be opened with: inspect.sh tx <txId>)"
      printf '%s\n' "$out" | pretty
      return 0
    fi
  done
  die "no history for '$id'"
}

cmd_logs() {
  local kind=${1:-peer} org="" n=30 pat="" follow=0
  shift || true
  while [ $# -gt 0 ]; do
    case $1 in
      -n) n=$2; shift;; -g) pat=$2; shift;; -f) follow=1;;
      itb|regulator|univb) org=$1;;
      *) die "unknown logs argument '$1'";;
    esac
    shift
  done
  local files="" o nl=$'\n'
  case $kind in
    peer) for o in ${org:-$ORGS}; do files="$files$LOG_DIR/peer-$o.log$nl"; done;;
    orderer) for o in ${org:-$(orderer_orgs)}; do files="$files$LOG_DIR/orderer-$o.log$nl"; done;;
    cc) for o in ${org:-$ORGS}; do files="$files$LOG_DIR/cc-$o.log$nl"; done;;
    ca) for o in ${org:-$ORGS}; do files="$files$LOG_DIR/ca-$o.log$nl"; done;;
    all) files="$(ls "$LOG_DIR"/*.log)";;
    *) die "logs kind must be peer, orderer, cc, ca or all";;
  esac
  local f
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    [ -f "$f" ] || { warn "no log $f"; continue; }
    hdr "$(basename "$f")   ($f)"
    if [ "$follow" = 1 ]; then
      if [ -n "$pat" ]; then tail -n "$n" -F "$f" | grep --line-buffered -E "$pat"; else tail -n "$n" -F "$f"; fi
    elif [ -n "$pat" ]; then grep -E "$pat" "$f" | tail -n "$n" | cut -c1-260
    else tail -n "$n" "$f" | cut -c1-260; fi
  done <<< "$files"
}

cmd_commits() {
  local o f
  for o in $ORGS; do
    f="$LOG_DIR/peer-$o.log"
    [ -f "$f" ] || continue
    hdr "peer0.$(domain_of "$o"): committed blocks"
    grep -E "Committed block \[" "$f" | tail -n "${1:-8}" | cut -c1-240
  done
  hdr "peer0.itb.local: endorsement and chaincode lines"
  grep -E "Entry chaincode|Exit chaincode|\[endorser\]|chaincode.*launch|ChaincodeStream|simulat" "$LOG_DIR/peer-itb.log" 2>/dev/null | tail -n 8 | cut -c1-240 || true
  [ ! -f "$LOG_DIR/cc-itb.log" ] || { hdr "chaincode process (cc-itb) log"; tail -n 5 "$LOG_DIR/cc-itb.log" | cut -c1-240; }
}

cmd_privacy() {
  need_net
  local -a extra=()
  while [ $# -gt 0 ]; do case $1 in --term) extra+=("$2"); shift;; *) die "unknown option $1";; esac; shift; done
  local terms="$TMP_DIR/privacy-terms.txt" personal="$TMP_DIR/privacy-personal.txt"
  mkdir -p "$TMP_DIR"
  : > "$terms"; : > "$personal"
  if [ -f "$RUN_DIR/smoke-sensitive.txt" ]; then
    grep -v '^#' "$RUN_DIR/smoke-sensitive.txt" | awk '$1=="holderRef" { print $2; next } { $1=""; sub(/^ /,""); print }' >> "$terms"
  fi
  local t
  for t in ${extra[@]+"${extra[@]}"}; do echo "$t" >> "$terms"; echo "$t" >> "$personal"; done
  [ -s "$terms" ] || die "no sensitive terms known: run native-fabric/smoke.sh first, or pass --term STRING"
  local nterms; nterms="$(wc -l < "$terms" | tr -d ' ')"
  local fails=0

  hdr "1. every block on the channel (decoded from the peer's ledger)"
  if L scan -terms "$terms"; then echo "PASS  blocks contain none of the $nterms sample NIMs, names or holderRef values"
  else echo "FAIL  sensitive data found in the blocks"; fails=$((fails + 1)); fi

  hdr "2. public world state (queries as $READER_USER)"
  local state_out="" st
  st="$(cc_query "$READER_ORG" "$READER_USER" "$(ctor ReadOracleKeys ITBMSP)" || true)"; state_out="$state_out$st"
  st="$(cc_query "$READER_ORG" "$READER_USER" "$(ctor ReadAuditAnchors)" || true)"; state_out="$state_out$st"
  if [ -f "$RUN_DIR/smoke-state.env" ]; then
    # shellcheck disable=SC1091
    . "$RUN_DIR/smoke-state.env"
    local id
    for id in "$SMOKE_ID_A" "$SMOKE_ID_A2" "$SMOKE_ID_B"; do
      st="$(cc_query "$READER_ORG" "$READER_USER" "$(ctor ReadDiploma ITBMSP "$id")" || true)"; state_out="$state_out$st"
      st="$(cc_query "$READER_ORG" "$READER_USER" "$(ctor GetDiplomaHistory ITBMSP "$id")" || true)"; state_out="$state_out$st"
    done
    st="$(cc_query "$READER_ORG" "$READER_USER" "$(ctor ReadDiploma UnivBMSP "$SMOKE_ID_C")" || true)"; state_out="$state_out$st"
    echo "      queried: diploma records and history of 4 diplomas, oracle keys, audit anchors"
  fi
  local bad=0
  while IFS= read -r t; do [ -n "$t" ] && printf '%s' "$state_out" | grep -qF -- "$t" && { echo "FAIL  '$t' appears in the public world state"; bad=1; }; done < "$terms"
  if [ "$bad" = 0 ]; then echo "PASS  world-state records, history, oracle keys and anchors contain none of the sample values"
  else fails=$((fails + 1)); fi

  hdr "3. what the blocks carry for the private collections (hashes only)"
  L blocks -last 200 | grep -E "private collection" | sed 's/^ */      /' | cut -c1-200 | head -3 || true
  echo "      ... (a collection write in a block is a hash of the key and of the value, never the data; totals are in section 1)"

  hdr "4. raw files on disk: block store, and where the holderRef values live"
  local o d f nf hr
  for o in $ORGS; do
    d="$DATA_DIR/peer-$o/ledgersData"
    [ -d "$d" ] || continue
    nf=0
    for f in "$d"/chains/chains/"$CHANNEL"/blockfile_*; do
      [ -f "$f" ] || continue
      while IFS= read -r t; do [ -n "$t" ] && grep -qaF -- "$t" "$f" && nf=$((nf + 1)); done < "$terms"
    done
    if [ "$nf" = 0 ]; then echo "PASS  peer-$o block files: none of the sample values"; else echo "FAIL  peer-$o block files contain $nf sample value(s)"; fails=$((fails + 1)); fi
    # NIMs and names (not the 64-hex pseudonyms) must not even be in the peer's state or private data stores
    nf=0
    while IFS= read -r t; do
      [ -n "$t" ] && [ "${#t}" -ne 64 ] && grep -rqaF -- "$t" "$d/stateLeveldb" "$d/pvtdataStore" 2>/dev/null && nf=$((nf + 1))
    done < "$terms"
    if [ "$nf" = 0 ]; then echo "PASS  peer-$o state and private-data stores: no NIM or name (only pseudonymous holderRef in collection members)"
    else echo "FAIL  peer-$o state/private stores contain $nf NIM or name value(s)"; fails=$((fails + 1)); fi
  done
  if [ -f "$RUN_DIR/smoke-sensitive.txt" ]; then
    echo "      holderRef pseudonyms in each peer's private data store (LevelDB files), by collection:"
    local kind val coll state present
    for o in $ORGS; do
      d="$DATA_DIR/peer-$o/ledgersData"
      [ -d "$d" ] || continue
      for coll in ITBMSP UnivBMSP; do
        case "$o:$coll" in itb:ITBMSP|univb:UnivBMSP|regulator:*) member=yes;; *) member=no;; esac
        while read -r kind val c state; do
          [ "$kind" = holderRef ] && [ "$c" = "$coll" ] || continue
          present=absent
          grep -rqaF -- "$val" "$d/pvtdataStore" "$d/stateLeveldb" 2>/dev/null && present=PRESENT
          printf '      peer-%-10s holders_%-9s (member=%-3s) holderRef of a %-6s diploma: %s\n' "$o" "$coll" "$member" "$state" "$present"
          if [ "$member" = no ] && [ "$present" = PRESENT ]; then echo "FAIL  a non-member peer holds this collection's private data"; fails=$((fails + 1)); fi
        done < <(grep -v '^#' "$RUN_DIR/smoke-sensitive.txt")
      done
    done
    echo "      (a purged value can linger in LevelDB files until compaction; the peer no longer serves it)"
  fi
  hdr "5. erasure evidence in the peer logs (PurgeHolder -> PurgePrivateData)"
  for o in $ORGS; do
    grep -h "Purging private data" "$LOG_DIR/peer-$o.log" 2>/dev/null | sed 's/^/      peer-'"$o"': /' | cut -c1-230 | tail -n 3 || true
  done
  echo
  if [ "$fails" = 0 ]; then echo "PRIVACY CHECK: PASS"; else echo "PRIVACY CHECK: FAIL ($fails problem(s))"; return 1; fi
}

case "${1:-}" in
  info) cmd_info ;;
  blocks) shift; cmd_blocks "${1:-5}" ;;
  block) shift; cmd_block "${1:-}" ;;
  tx) shift; cmd_tx "${1:-}" ;;
  follow) shift; cmd_follow "${1:-0}" ;;
  events) shift; cmd_events "${1:-50}" ;;
  state) shift; cmd_state "$@" ;;
  history) shift; cmd_history "$@" ;;
  logs) shift; cmd_logs "$@" ;;
  commits) shift; cmd_commits "$@" ;;
  privacy-check|privacy) shift; cmd_privacy "$@" ;;
  ""|-h|--help|help) sed -n '2,19p' "${BASH_SOURCE[0]}" ;;
  *) sed -n '2,19p' "${BASH_SOURCE[0]}" >&2; die "unknown subcommand '$1'" ;;
esac
