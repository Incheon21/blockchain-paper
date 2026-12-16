#!/usr/bin/env bash
# Native (no Docker) Hyperledger Fabric network for the diploma registry.
#
#   fabric.sh setup    download the pinned Fabric / Fabric CA binaries (once)
#   fabric.sh up       CAs, enrollment, orderer(s), peers, channel 'diplomas' (and chaincode if deployed)
#   fabric.sh deploy   build + package + install + approve + commit diploma-registry, start chaincode
#   fabric.sh status   processes, memory, channel and chaincode state
#   fabric.sh down     stop exactly the processes this script started (data is kept)
#   fabric.sh peer-stop|peer-start|orderer-stop|orderer-start ORG   stop or start one node (failure drill)
#   fabric.sh reset    down + delete native-fabric/run (ledgers, crypto) for a clean slate
set -euo pipefail
# shellcheck source=lib.sh
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

CC_COLLECTIONS="$REPO_DIR/chaincode/collections_config.json"
CC_BIN="$BIN_DIR/diploma-registry"
LOG_FORMAT='%{time:2006-01-02 15:04:05.000 MST} [%{module}] %{shortfunc} -> %{level:.4s} %{message}'
GOMEMLIMIT_PEER="${GOMEMLIMIT_PEER:-384MiB}"
GOMEMLIMIT_ORDERER="${GOMEMLIMIT_ORDERER:-192MiB}"
GOMEMLIMIT_SMALL="${GOMEMLIMIT_SMALL:-128MiB}"

# ------------------------------------------------------------------ setup ----
cmd_setup() {
  mkdir -p "$BIN_DIR" "$CFG_DIR" "$LOG_DIR" "$PID_DIR" "$DATA_DIR" "$ART_DIR" "$TMP_DIR"
  if [ -x "$BIN_DIR/peer" ] && [ -x "$BIN_DIR/fabric-ca-server" ] && [ -d "$BIN_DIR/builders/ccaas/bin" ]; then
    info "binaries already in $BIN_DIR"
  else
    command -v curl >/dev/null || die "curl is required"
    [ "$(uname -s)-$(uname -m)" = "Darwin-arm64" ] || warn "versions.env pins darwin-arm64 binaries; this is $(uname -s)-$(uname -m). Edit native-fabric/versions.env for your platform."
    local dl; dl="$(mktemp -d "${TMPDIR:-/tmp}/nf-dl.XXXXXX")"
    log "downloading Fabric $FABRIC_VERSION and Fabric CA $FABRIC_CA_VERSION (about 130 MB)"
    curl -fL --progress-bar -o "$dl/fabric.tgz" "$FABRIC_URL" || die "download failed: $FABRIC_URL"
    curl -fL --progress-bar -o "$dl/ca.tgz" "$FABRIC_CA_URL" || die "download failed: $FABRIC_CA_URL"
    [ "$(shasum -a 256 "$dl/fabric.tgz" | cut -d' ' -f1)" = "$FABRIC_SHA256" ] || die "checksum mismatch for the Fabric tarball (expected $FABRIC_SHA256)"
    [ "$(shasum -a 256 "$dl/ca.tgz" | cut -d' ' -f1)" = "$FABRIC_CA_SHA256" ] || die "checksum mismatch for the Fabric CA tarball (expected $FABRIC_CA_SHA256)"
    info "checksums match the pins in native-fabric/versions.env"
    mkdir -p "$dl/f" "$dl/c"
    tar -xzf "$dl/fabric.tgz" -C "$dl/f"
    tar -xzf "$dl/ca.tgz" -C "$dl/c"
    cp "$dl"/f/bin/* "$dl"/c/bin/* "$BIN_DIR/"
    rm -rf "$BIN_DIR/builders" "$BIN_DIR/config"
    cp -R "$dl/f/builders" "$BIN_DIR/builders"
    cp -R "$dl/f/config" "$BIN_DIR/config"
    rm -rf "$dl"
    xattr -dr com.apple.quarantine "$BIN_DIR" 2>/dev/null || true
  fi
  # core.yaml: the external builder (the official ccaas builder that ships in
  # the release tarball) points at a host path.
  cp "$BIN_DIR/config/orderer.yaml" "$CFG_DIR/orderer.yaml"
  # vm.endpoint is cleared so the peer registers no Docker health check (there is no Docker).
  sed -e "s|path: /opt/hyperledger/ccaas_builder|path: $BIN_DIR/builders/ccaas|" \
      -e "s|^    endpoint: unix:///var/run/docker.sock|    endpoint:|" "$BIN_DIR/config/core.yaml" > "$CFG_DIR/core.yaml"
  grep -q "path: $BIN_DIR/builders/ccaas" "$CFG_DIR/core.yaml" || die "could not point core.yaml at the ccaas builder"
  log "versions"
  "$BIN_DIR/peer" version | grep -E 'Version|OS/Arch' | sed 's/^ */    peer /'
  "$BIN_DIR/fabric-ca-server" version | grep Version | sed 's/^ */    fabric-ca-server /'
}

check_setup() { { [ -x "$BIN_DIR/peer" ] && [ -f "$CFG_DIR/core.yaml" ]; } || cmd_setup; }

# ------------------------------------------------------------------ CAs ------
start_cas() {
  local o d
  for o in $ORGS; do
    d="$(domain_of "$o")"
    mkdir -p "$RUN_DIR/ca/$o"
    if port_in_use "$(ca_port "$o")" && ! proc_alive "ca-$o"; then die "port $(ca_port "$o") is in use by another program"; fi
    start_proc "ca-$o" \
      FABRIC_CA_SERVER_HOME="$RUN_DIR/ca/$o" FABRIC_CA_SERVER_CA_NAME="ca-$o" \
      FABRIC_CA_SERVER_TLS_ENABLED=true FABRIC_CA_SERVER_PORT="$(ca_port "$o")" \
      FABRIC_CA_SERVER_OPERATIONS_LISTENADDRESS="127.0.0.1:$(ca_ops_port "$o")" \
      FABRIC_CA_SERVER_CSR_HOSTS="localhost,ca.$d" GOMEMLIMIT="$GOMEMLIMIT_SMALL" \
      -- "$BIN_DIR/fabric-ca-server" start -b "$CA_ADMIN_USER:$CA_ADMIN_PASS"
  done
  for o in $ORGS; do
    wait_for "CA $o" 30 curl -fsk "https://localhost:$(ca_port "$o")/cainfo" || die "ca-$o did not answer; see $LOG_DIR/ca-$o.log"
  done
}

enroll_all() {
  if [ -f "$ORG_DIR/.enrolled" ]; then info "identities already enrolled"; return; fi
  log "enrolling node and application identities (3 orgs in parallel)"
  mkdir -p "$ORG_DIR/fabric-ca"
  local o pids="" pid failed=0
  for o in $ORGS; do
    mkdir -p "$ORG_DIR/fabric-ca/$o"
    # enroll-org.sh expects ca-cert.pem and tls-cert.pem of the CA under fabric-ca/<org>
    cp "$RUN_DIR/ca/$o/ca-cert.pem" "$RUN_DIR/ca/$o/tls-cert.pem" "$ORG_DIR/fabric-ca/$o/"
    ( ORG="$o" DOMAIN="$(domain_of "$o")" MSPID="$(msp_of "$o")" CA_PORT="$(ca_port "$o")" \
        CA_ADMIN_USER="$CA_ADMIN_USER" CA_ADMIN_PASS="$CA_ADMIN_PASS" USERS="$(users_of "$o")" \
        ORG_BASE="$ORG_DIR" CA_HOST=localhost HOME="$TMP_DIR" FABRIC_CA_CLIENT_HOME="$TMP_DIR/ca-client-$o" TMPDIR="$TMP_DIR" \
        PATH="$BIN_DIR:$PATH" sh "$NET_DIR/scripts/enroll-org.sh" ) &
    pids="$pids $!"
  done
  for pid in $pids; do wait "$pid" || failed=1; done
  [ "$failed" -eq 0 ] || die "enrollment failed (see messages above); run 'make native-fabric-reset' for a clean retry"
  : > "$ORG_DIR/tls-ca-bundle.pem"
  for o in $ORGS; do cat "$RUN_DIR/ca/$o/ca-cert.pem" >> "$ORG_DIR/tls-ca-bundle.pem"; done
  date -u +%FT%TZ > "$ORG_DIR/.enrolled"
}

# ------------------------------------------------------------ channel block --
render_configtx() {
  local o d
  {
    echo "# Generated by native-fabric/fabric.sh (design of network/configtx.yaml; $ORDERERS orderer(s) on localhost)."
    echo "Organizations:"
    for o in $ORGS; do
      d="$(domain_of "$o")"
      cat <<YAML
  - &$o
    Name: $(msp_of "$o")
    ID: $(msp_of "$o")
    MSPDir: $ORG_DIR/peerOrganizations/$d/msp
    Policies:
      Readers: {Type: Signature, Rule: "OR('$(msp_of "$o").member')"}
      Writers: {Type: Signature, Rule: "OR('$(msp_of "$o").member')"}
      Admins: {Type: Signature, Rule: "OR('$(msp_of "$o").admin')"}
      Endorsement: {Type: Signature, Rule: "OR('$(msp_of "$o").peer')"}
YAML
      case " $(orderer_orgs) " in *" $o "*) printf '    OrdererEndpoints:\n      - localhost:%s\n' "$(orderer_port "$o")";; esac
      printf '    AnchorPeers:\n      - {Host: localhost, Port: %s}\n' "$(peer_port "$o")"
    done
    cat <<'YAML'
Capabilities:
  Channel: &ChannelCapabilities
    V2_0: true
  Orderer: &OrdererCapabilities
    V2_0: true
  Application: &ApplicationCapabilities
    V2_5: true
Application: &ApplicationDefaults
  Organizations:
  Policies:
    Readers: {Type: ImplicitMeta, Rule: "ANY Readers"}
    Writers: {Type: ImplicitMeta, Rule: "ANY Writers"}
    Admins: {Type: ImplicitMeta, Rule: "MAJORITY Admins"}
    LifecycleEndorsement: {Type: ImplicitMeta, Rule: "MAJORITY Endorsement"}
    Endorsement: {Type: ImplicitMeta, Rule: "MAJORITY Endorsement"}
  Capabilities:
    <<: *ApplicationCapabilities
Orderer: &OrdererDefaults
  OrdererType: etcdraft
  EtcdRaft:
    Consenters:
YAML
    for o in $(orderer_orgs); do
      printf '      - Host: localhost\n        Port: %s\n        ClientTLSCert: %s/tls/server.crt\n        ServerTLSCert: %s/tls/server.crt\n' \
        "$(orderer_port "$o")" "$(orderer_dir "$o")" "$(orderer_dir "$o")"
    done
    cat <<'YAML'
  BatchTimeout: 2s
  BatchSize:
    MaxMessageCount: 10
    AbsoluteMaxBytes: 99 MB
    PreferredMaxBytes: 512 KB
  Organizations:
  Policies:
    Readers: {Type: ImplicitMeta, Rule: "ANY Readers"}
    Writers: {Type: ImplicitMeta, Rule: "ANY Writers"}
    Admins: {Type: ImplicitMeta, Rule: "MAJORITY Admins"}
    BlockValidation: {Type: ImplicitMeta, Rule: "ANY Writers"}
  Capabilities:
    <<: *OrdererCapabilities
Channel: &ChannelDefaults
  Policies:
    Readers: {Type: ImplicitMeta, Rule: "ANY Readers"}
    Writers: {Type: ImplicitMeta, Rule: "ANY Writers"}
    Admins: {Type: ImplicitMeta, Rule: "MAJORITY Admins"}
  Capabilities:
    <<: *ChannelCapabilities
Profiles:
  DiplomasChannel:
    <<: *ChannelDefaults
    Orderer:
      <<: *OrdererDefaults
      Organizations:
        - *itb
        - *regulator
        - *univb
    Application:
      <<: *ApplicationDefaults
      Organizations:
        - *itb
        - *regulator
        - *univb
YAML
  } > "$ART_DIR/configtx.yaml"
}

make_genesis() {
  if [ -f "$ART_DIR/$CHANNEL.block" ]; then info "genesis block exists"; return; fi
  log "generating the genesis block of channel '$CHANNEL' (configtxgen)"
  render_configtx
  FABRIC_CFG_PATH="$ART_DIR" "$BIN_DIR/configtxgen" -configPath "$ART_DIR" -profile DiplomasChannel \
    -channelID "$CHANNEL" -outputBlock "$ART_DIR/$CHANNEL.block" 2>&1 | tail -3 | sed 's/^/    /' >&2 || true
  [ -f "$ART_DIR/$CHANNEL.block" ] || die "configtxgen did not write the genesis block (see $ART_DIR/configtx.yaml)"
}

# --------------------------------------------------------------- orderers ----
start_orderers_for() { # ORG...
  local o
  for o in "$@"; do
    mkdir -p "$DATA_DIR/orderer-$o"
    if port_in_use "$(orderer_port "$o")" && ! proc_alive "orderer-$o"; then die "port $(orderer_port "$o") is in use"; fi
    start_proc "orderer-$o" \
      FABRIC_CFG_PATH="$CFG_DIR" FABRIC_LOGGING_SPEC="${FABRIC_LOG:-info}" FABRIC_LOGGING_FORMAT="$LOG_FORMAT" GOMEMLIMIT="$GOMEMLIMIT_ORDERER" \
      ORDERER_GENERAL_LISTENADDRESS=127.0.0.1 ORDERER_GENERAL_LISTENPORT="$(orderer_port "$o")" \
      ORDERER_GENERAL_LOCALMSPID="$(msp_of "$o")" ORDERER_GENERAL_LOCALMSPDIR="$(orderer_dir "$o")/msp" \
      ORDERER_GENERAL_TLS_ENABLED=true ORDERER_GENERAL_TLS_PRIVATEKEY="$(orderer_dir "$o")/tls/server.key" \
      ORDERER_GENERAL_TLS_CERTIFICATE="$(orderer_dir "$o")/tls/server.crt" \
      ORDERER_GENERAL_TLS_ROOTCAS="[$ORG_DIR/tls-ca-bundle.pem]" ORDERER_GENERAL_TLS_CLIENTAUTHREQUIRED=false \
      ORDERER_GENERAL_CLUSTER_CLIENTCERTIFICATE="$(orderer_dir "$o")/tls/server.crt" \
      ORDERER_GENERAL_CLUSTER_CLIENTPRIVATEKEY="$(orderer_dir "$o")/tls/server.key" \
      ORDERER_GENERAL_CLUSTER_ROOTCAS="[$ORG_DIR/tls-ca-bundle.pem]" \
      ORDERER_GENERAL_BOOTSTRAPMETHOD=none ORDERER_CHANNELPARTICIPATION_ENABLED=true \
      ORDERER_ADMIN_TLS_ENABLED=true ORDERER_ADMIN_TLS_PRIVATEKEY="$(orderer_dir "$o")/tls/server.key" \
      ORDERER_ADMIN_TLS_CERTIFICATE="$(orderer_dir "$o")/tls/server.crt" \
      ORDERER_ADMIN_TLS_ROOTCAS="[$ORG_DIR/tls-ca-bundle.pem]" ORDERER_ADMIN_TLS_CLIENTROOTCAS="[$ORG_DIR/tls-ca-bundle.pem]" \
      ORDERER_ADMIN_TLS_CLIENTAUTHREQUIRED=true ORDERER_ADMIN_LISTENADDRESS="127.0.0.1:$(admin_port "$o")" \
      ORDERER_OPERATIONS_LISTENADDRESS="127.0.0.1:$(ord_ops_port "$o")" \
      ORDERER_FILELEDGER_LOCATION="$DATA_DIR/orderer-$o/ledger" \
      ORDERER_CONSENSUS_WALDIR="$DATA_DIR/orderer-$o/etcdraft/wal" ORDERER_CONSENSUS_SNAPDIR="$DATA_DIR/orderer-$o/etcdraft/snapshot" \
      -- "$BIN_DIR/orderer"
  done
  for o in "$@"; do
    wait_for "orderer $o" 40 osnadmin "$o" list || die "orderer-$o admin API did not come up; see $LOG_DIR/orderer-$o.log"
  done
}

start_orderers() { start_orderers_for $(orderer_orgs); }

join_orderers() {
  local o i=0
  for o in $(orderer_orgs); do
    if osnadmin "$o" list 2>&1 | grep -q "\"$CHANNEL\""; then info "orderer-$o already on $CHANNEL"; continue; fi
    log "joining orderer-$o to $CHANNEL"
    osnadmin "$o" join --channelID "$CHANNEL" --config-block "$ART_DIR/$CHANNEL.block" 2>&1 | sed 's/^/    /' >&2
  done
  # a Raft cluster needs a leader before the first transaction
  until osnadmin itb list --channelID "$CHANNEL" 2>&1 | grep -q '"status": *"active"'; do
    i=$((i + 1)); [ "$i" -le 40 ] || die "orderer channel did not become active (see $LOG_DIR/orderer-itb.log)"; sleep 1
  done
}

# ------------------------------------------------------------------ peers ----
start_peer() { # ORG
  local o=$1 d p
  d="$(domain_of "$o")"; p="$(peer_port "$o")"
  mkdir -p "$DATA_DIR/peer-$o"
  if port_in_use "$p" && ! proc_alive "peer-$o"; then die "port $p is in use"; fi
  start_proc "peer-$o" \
    FABRIC_CFG_PATH="$CFG_DIR" FABRIC_LOGGING_SPEC="${FABRIC_LOG:-info}" FABRIC_LOGGING_FORMAT="$LOG_FORMAT" GOMEMLIMIT="$GOMEMLIMIT_PEER" \
    CORE_PEER_ID="peer0.$d" CORE_PEER_LOCALMSPID="$(msp_of "$o")" CORE_PEER_MSPCONFIGPATH="$(peer_dir "$o")/msp" \
    CORE_PEER_LISTENADDRESS="127.0.0.1:$p" CORE_PEER_ADDRESS="localhost:$p" \
    CORE_PEER_CHAINCODELISTENADDRESS="127.0.0.1:$(peer_cc_listen_port "$o")" CORE_PEER_CHAINCODEADDRESS="localhost:$(peer_cc_listen_port "$o")" \
    CORE_PEER_GOSSIP_BOOTSTRAP="localhost:$p" CORE_PEER_GOSSIP_EXTERNALENDPOINT="localhost:$p" \
    CORE_PEER_GOSSIP_ENDPOINT="localhost:$p" CORE_PEER_GOSSIP_ORGLEADER=true CORE_PEER_GOSSIP_USELEADERELECTION=false \
    CORE_PEER_TLS_ENABLED=true CORE_PEER_TLS_CERT_FILE="$(peer_dir "$o")/tls/server.crt" \
    CORE_PEER_TLS_KEY_FILE="$(peer_dir "$o")/tls/server.key" CORE_PEER_TLS_ROOTCERT_FILE="$(peer_dir "$o")/tls/ca.crt" \
    CORE_PEER_FILESYSTEMPATH="$DATA_DIR/peer-$o" CORE_LEDGER_SNAPSHOTS_ROOTDIR="$DATA_DIR/peer-$o/snapshots" CORE_LEDGER_STATE_STATEDATABASE=goleveldb \
    CORE_OPERATIONS_LISTENADDRESS="127.0.0.1:$(peer_ops_port "$o")" CORE_METRICS_PROVIDER=disabled CORE_LEDGER_PVTDATASTORE_PURGEINTERVAL=3 \
    -- "$BIN_DIR/peer" node start
}

wait_peer() { # ORG
  wait_for "peer $1" 60 curl -fs "http://127.0.0.1:$(peer_ops_port "$1")/healthz" || die "peer-$1 did not become healthy; see $LOG_DIR/peer-$1.log"
}

start_peers() {
  local o
  for o in $ORGS; do start_peer "$o"; done
  for o in $ORGS; do wait_peer "$o"; done
}

join_peers() {
  local o
  for o in $ORGS; do
    # /healthz answers before the gRPC endpoint accepts connections (seen on restart): wait for gRPC itself
    wait_for "peer $o gRPC" 30 cli_as "$o" "$(admin_of "$o")" peer channel list || die "peer0.$(domain_of "$o") gRPC endpoint not reachable; see $LOG_DIR/peer-$o.log"
    if cli_as "$o" "$(admin_of "$o")" peer channel list 2>&1 | grep -qx "$CHANNEL"; then info "peer0.$(domain_of "$o") already joined"; continue; fi
    log "joining peer0.$(domain_of "$o") to $CHANNEL"
    cli_as "$o" "$(admin_of "$o")" peer channel join -b "$ART_DIR/$CHANNEL.block" 2>&1 | sed 's/^/    /' >&2 || die "peer join failed for $o"
  done
}

start_chaincodes() {
  [ -f "$CC_ENV_FILE" ] || return 0
  local o id
  for o in $ORGS; do
    id="$(grep "^CC_ID_$(echo "$o" | tr '[:lower:]' '[:upper:]')=" "$CC_ENV_FILE" | cut -d= -f2-)"
    [ -n "$id" ] || continue
    start_proc "cc-$o" CHAINCODE_SERVER_ADDRESS="127.0.0.1:$(cc_port "$o")" CHAINCODE_ID="$id" CHAINCODE_TLS_DISABLED=true \
      GOMEMLIMIT="$GOMEMLIMIT_SMALL" -- "$CC_BIN"
  done
}

print_summary() {
  local o ord="" cc="NOT deployed yet (run: make native-fabric-deploy)"
  for o in $(orderer_orgs); do ord="$ord $o=localhost:$(orderer_port "$o")(admin $(admin_port "$o"))"; done
  [ -f "$CC_ENV_FILE" ] && cc="diploma-registry running as native processes (CCaaS, localhost:9991 9992 9993)"
  cat >&2 <<SUMMARY

==> native Fabric network is up (no Docker); everything listens on localhost
    Channel     $CHANNEL ($ORDERERS orderer, LevelDB state, TLS on)
    Peers       ITB localhost:7051   Regulator localhost:8051   UnivB localhost:9051
    Orderer(s) $ord
    CAs         ITB localhost:7054   Regulator localhost:8054   UnivB localhost:9054
    Chaincode   $cc
    Identities  $ORG_DIR/peerOrganizations/<domain>/users/<user>/{msp,tls}
    Logs        $LOG_DIR/<process>.log
  Next:
    make native-fabric-deploy                 first time only: install and commit the chaincode
    make native-fabric-smoke                  end-to-end test with real transactions
    make native-fabric-inspect ARGS=follow    live block viewer (keep it open while you demo)
    make native-fabric-status                 processes and memory
    make native-fabric-down                   stop everything (data is kept; native-fabric-reset wipes it)
SUMMARY
}

cmd_up() {
  check_setup
  mkdir -p "$LOG_DIR" "$PID_DIR" "$DATA_DIR" "$ART_DIR" "$TMP_DIR"
  log "memory before start: $(vm_stat 2>/dev/null | awk '/Pages free|Pages inactive/ {gsub("\\.","",$NF); s+=$NF} END {printf "%d MB free+inactive", s*16384/1048576}')"
  echo "$ORDERERS" > "$RUN_DIR/orderers"
  start_cas
  enroll_all
  make_genesis
  start_orderers
  join_orderers
  start_chaincodes
  start_peers
  join_peers
  print_summary
}

# ----------------------------------------------------------------- deploy ----
installed_id() { # ORG
  cli_as "$1" "$(admin_of "$1")" peer lifecycle chaincode queryinstalled 2>/dev/null \
    | sed -n "s/^Package ID: \\(.*\\), Label: $CC_LABEL\$/\\1/p" | head -n 1 || true
}
committed_sequence() {
  cli_as itb "$(admin_of itb)" peer lifecycle chaincode querycommitted --channelID "$CHANNEL" --name "$CC_NAME" 2>/dev/null \
    | sed -n 's/.*Sequence: \([0-9][0-9]*\).*/\1/p' | head -n 1 || true
}

cmd_deploy() {
  local o id seq line i n
  for o in $ORGS; do proc_alive "peer-$o" || die "peer-$o is not running. Run: make native-fabric-up"; done
  [ -f "$CC_COLLECTIONS" ] || die "$CC_COLLECTIONS not found"
  log "building the chaincode binary (go build, native)"
  (cd "$REPO_DIR/chaincode" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$CC_BIN" .) || die "chaincode build failed"

  : > "$CC_ENV_FILE.tmp"
  for o in $ORGS; do
    id="$(installed_id "$o")"
    if [ -z "$id" ]; then
      log "packaging and installing $CC_LABEL on peer0.$(domain_of "$o")"
      local pk="$ART_DIR/pkg-$o"
      rm -rf "$pk"
      CC_ADDRESS="localhost:$(cc_port "$o")" CC_LABEL="$CC_LABEL" sh "$REPO_DIR/chaincode/ccaas/package.sh" "$pk" >/dev/null
      cli_as "$o" "$(admin_of "$o")" peer lifecycle chaincode install "$pk/$CC_LABEL.tar.gz" 2>&1 | sed 's/^/    /' >&2 || true
      i=0
      while [ -z "$id" ]; do
        id="$(installed_id "$o")"
        i=$((i + 1)); [ -n "$id" ] || [ "$i" -lt 30 ] || die "install on $o did not register package label $CC_LABEL"
        [ -n "$id" ] || sleep 2
      done
    else
      info "package already installed on $o"
    fi
    printf 'CC_ID_%s=%s\n' "$(echo "$o" | tr '[:lower:]' '[:upper:]')" "$id" >> "$CC_ENV_FILE.tmp"
  done
  mv "$CC_ENV_FILE.tmp" "$CC_ENV_FILE"

  log "starting the chaincode processes (one per org, plain native processes)"
  for o in $ORGS; do stop_proc "cc-$o"; done
  start_chaincodes
  sleep 1
  for o in $ORGS; do proc_alive "cc-$o" || die "cc-$o is not running; see $LOG_DIR/cc-$o.log"; done

  seq="$(committed_sequence)"
  if [ -n "$seq" ] && [ "$seq" -gt "$CC_SEQUENCE" ]; then die "committed sequence is $seq but CC_SEQUENCE=$CC_SEQUENCE in network/.env"; fi
  if [ "$seq" = "$CC_SEQUENCE" ]; then
    info "chaincode $CC_NAME sequence $seq is already committed"
  else
    local -a oflags=() pflags=()
    while IFS= read -r line; do oflags+=("$line"); done < <(orderer_flags itb)
    for o in $ORGS; do
      id="$(grep "^CC_ID_$(echo "$o" | tr '[:lower:]' '[:upper:]')=" "$CC_ENV_FILE" | cut -d= -f2-)"
      log "approving for $(msp_of "$o")"
      cli_as "$o" "$(admin_of "$o")" peer lifecycle chaincode approveformyorg "${oflags[@]}" \
        --channelID "$CHANNEL" --name "$CC_NAME" --version "$CC_VERSION" --package-id "$id" --sequence "$CC_SEQUENCE" \
        --signature-policy "$CC_POLICY" --collections-config "$CC_COLLECTIONS" 2>&1 | sed 's/^/    /' >&2 || die "approve failed for $o"
    done
    while IFS= read -r line; do pflags+=("$line"); done < <(peer_conn_flags itb regulator univb)
    log "committing the definition (approved by all three orgs)"
    n=0
    until cli_as itb "$(admin_of itb)" peer lifecycle chaincode commit "${oflags[@]}" "${pflags[@]}" \
        --channelID "$CHANNEL" --name "$CC_NAME" --version "$CC_VERSION" --sequence "$CC_SEQUENCE" \
        --signature-policy "$CC_POLICY" --collections-config "$CC_COLLECTIONS" 2>&1 | sed 's/^/    /' >&2; do
      n=$((n + 1)); [ "$n" -lt 3 ] || die "commit failed"; sleep 3
    done
  fi
  i=0
  until [ "$(committed_sequence)" = "$CC_SEQUENCE" ]; do i=$((i + 1)); [ "$i" -lt 20 ] || die "definition not visible after commit"; sleep 1; done
  log "deployed $CC_NAME $CC_VERSION sequence $CC_SEQUENCE"
  cli_as itb "$(admin_of itb)" peer lifecycle chaincode querycommitted --channelID "$CHANNEL" 2>&1 | sed 's/^/    /' >&2 || true
  info "next: make native-fabric-smoke"
}

# ----------------------------------------------------------------- status ----
cmd_status() {
  log "processes (pid files in $PID_DIR)"
  mem_report >&2
  local o
  for o in $ORGS; do
    printf '    peer0.%-14s channels=[%s]\n' "$(domain_of "$o")" \
      "$(if proc_alive "peer-$o"; then cli_as "$o" "$(admin_of "$o")" peer channel list 2>&1 | grep -v -e 'Channels peers' -e '^$' | tr '\n' ' '; else echo DOWN; fi)" >&2
  done
  for o in $(orderer_orgs); do
    printf '    orderer-%-12s %s\n' "$o" "$(if proc_alive "orderer-$o"; then osnadmin "$o" list 2>&1 | tr -d '\n ' | cut -c1-140; else echo DOWN; fi)" >&2
  done
  if proc_alive peer-itb; then
    log "committed chaincode"
    cli_as itb "$(admin_of itb)" peer lifecycle chaincode querycommitted --channelID "$CHANNEL" 2>&1 | sed 's/^/    /' >&2 || true
  fi
}

# ------------------------------------------------------------------- down ----
cmd_down() {
  local n
  log "stopping the processes recorded in $PID_DIR"
  # reverse dependency order: chaincode, peers, orderers, CAs, anything else
  for n in $(recorded_procs | grep '^cc-' || true) $(recorded_procs | grep '^peer-' || true) \
           $(recorded_procs | grep '^orderer-' || true) $(recorded_procs | grep '^ca-' || true) \
           $(recorded_procs | grep -v -e '^cc-' -e '^peer-' -e '^orderer-' -e '^ca-' || true); do
    stop_proc "$n"; info "stopped $n"
  done
}

cmd_reset() {
  cmd_down
  case "$RUN_DIR" in */native-fabric/run) rm -rf "$RUN_DIR"; log "removed $RUN_DIR (ledgers, crypto, logs)";; *) die "refusing to remove unexpected path $RUN_DIR";; esac
}

case "${1:-}" in
  setup)  cmd_setup ;;
  up)     cmd_up ;;
  deploy) check_setup; cmd_deploy ;;
  status) cmd_status ;;
  peer-stop)  stop_proc "peer-${2:?org}"; info "stopped peer-$2" ;;
  orderer-stop)  stop_proc "orderer-${2:?org}"; info "stopped orderer-$2" ;;
  orderer-start) start_orderers_for "${2:?org}"; info "started orderer-$2" ;;
  peer-start) start_peer "${2:?org}"; wait_peer "$2"; info "started peer-$2" ;;
  down)   cmd_down ;;
  reset)  cmd_reset ;;
  *) sed -n '2,11p' "${BASH_SOURCE[0]}"; [ -z "${1:-}" ] || exit 1 ;;
esac
