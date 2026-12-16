#!/usr/bin/env bash
# Fabric development network for the diploma registry.
#
#   network/network.sh up         start CAs, enroll identities, create the channel, join peers
#   network/network.sh deploy-cc  package, install, approve and commit diploma-registry (CCaaS)
#   network/network.sh status     show containers, channel membership, committed chaincode
#   network/network.sh down       stop everything and DELETE volumes and generated crypto
#
# All commands are idempotent (re-running skips what is already done) and fail
# with a message that says what to do next.
set -euo pipefail

# shellcheck source=scripts/lib.sh
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/scripts/lib.sh"

usage() {
  cat <<USAGE
Usage: network/network.sh <command>

  up         bring up CAs, enroll identities, orderers, peers, CouchDB; create channel '$CHANNEL'
  deploy-cc  deploy chaincode '$CC_NAME' $CC_VERSION (sequence $CC_SEQUENCE) as a service
  status     show the state of the network
  down       remove containers, volumes and generated crypto (a clean slate)

Versions and dev settings are pinned in network/.env.
USAGE
}

# ------------------------------------------------------------------- up ------
enroll_org() { # ORG
  local org=$1
  log "enrolling identities for $org against ca.$org.local"
  docker run --rm --network "$NETWORK_NAME" --user "$HOST_UID:$HOST_GID" -e HOME=/tmp -e FABRIC_CA_CLIENT_HOME=/tmp/fabric-ca-client \
    -e ORG="$org" -e DOMAIN="$(domain_of "$org")" -e MSPID="$(msp_of "$org")" \
    -e CA_PORT="$(ca_port "$org")" -e CA_ADMIN_USER -e CA_ADMIN_PASS \
    -e USERS="$(users_of "$org")" \
    -v "$ORG_DIR:/organizations" -v "$NET_DIR/scripts:/scripts:ro" \
    --entrypoint sh "$CA_IMAGE" /scripts/enroll-org.sh \
    || { warn "enrollment for $org failed"; return 1; }
}

generate_channel_block() {
  if [ -f "$ART_DIR/$CHANNEL.block" ]; then
    info "channel genesis block already exists"
    return
  fi
  log "generating the genesis block for channel '$CHANNEL' (configtxgen)"
  docker run --rm --user "$HOST_UID:$HOST_GID" -e FABRIC_CFG_PATH=/config \
    -v "$NET_DIR/configtx.yaml:/config/configtx.yaml:ro" \
    -v "$ORG_DIR:/organizations:ro" -v "$ART_DIR:/channel-artifacts" \
    "$TOOLS_IMAGE" configtxgen -profile DiplomasChannel -channelID "$CHANNEL" \
    -outputBlock "/channel-artifacts/$CHANNEL.block" \
    || die "configtxgen failed; check network/configtx.yaml and the enrolled certificates"
}

join_orderers() {
  local org i
  for org in $ORGS; do
    i=0
    until osnadmin "$org" list >/dev/null 2>&1; do
      i=$((i + 1))
      [ "$i" -le 30 ] || die "orderer0.$(domain_of "$org") admin API did not come up. Check: docker logs orderer0.$(domain_of "$org")"
      sleep 2
    done
  done
  for org in $ORGS; do
    if osnadmin "$org" list 2>&1 | grep -q "\"$CHANNEL\""; then
      info "orderer0.$(domain_of "$org") already on channel $CHANNEL"
    else
      log "joining orderer0.$(domain_of "$org") to $CHANNEL"
      osnadmin "$org" join --channelID "$CHANNEL" --config-block "/channel-artifacts/$CHANNEL.block" 2>&1 \
        | sed 's/^/    /' >&2
      osnadmin "$org" list 2>&1 | grep -q "\"$CHANNEL\"" \
        || die "orderer0.$(domain_of "$org") did not join $CHANNEL (run: network/network.sh status)"
    fi
  done
}

join_peers() {
  local org i
  for org in $ORGS; do
    i=0
    until cli_as "$org" "$(admin_of "$org")" peer channel list >/dev/null 2>&1; do
      i=$((i + 1))
      [ "$i" -le 30 ] || die "peer0.$(domain_of "$org") is not answering. Check: docker logs peer0.$(domain_of "$org")"
      sleep 2
    done
    if cli_as "$org" "$(admin_of "$org")" peer channel list 2>&1 | grep -qx "$CHANNEL"; then
      info "peer0.$(domain_of "$org") already joined to $CHANNEL"
      continue
    fi
    log "joining peer0.$(domain_of "$org") to $CHANNEL"
    i=0
    until cli_as "$org" "$(admin_of "$org")" peer channel join -b "/channel-artifacts/$CHANNEL.block" >/tmp/join.$$ 2>&1; do
      i=$((i + 1))
      if [ "$i" -ge 10 ]; then cat /tmp/join.$$ >&2; rm -f /tmp/join.$$; die "peer join failed for $org"; fi
      sleep 3
    done
    rm -f /tmp/join.$$
  done
}

cmd_up() {
  preflight
  mkdir -p "$ART_DIR" "$ORG_DIR/fabric-ca/itb" "$ORG_DIR/fabric-ca/regulator" "$ORG_DIR/fabric-ca/univb"

  log "starting the three Fabric CAs"
  dc up -d ca.itb.local ca.regulator.local ca.univb.local

  if [ -f "$ORG_DIR/.enrolled" ]; then
    info "identities already enrolled ($ORG_DIR/.enrolled)"
  else
    local org pids="" pid failed=0
    # The three CAs are independent, so enroll in parallel.
    for org in $ORGS; do enroll_org "$org" & pids="$pids $!"; done
    for pid in $pids; do wait "$pid" || failed=1; done
    [ "$failed" -eq 0 ] || die "enrollment failed (see messages above). Run 'network/network.sh down' for a clean retry."
    : > "$ORG_DIR/tls-ca-bundle.pem"
    for org in $ORGS; do cat "$ORG_DIR/fabric-ca/$org/ca-cert.pem" >> "$ORG_DIR/tls-ca-bundle.pem"; done
    date -u +%FT%TZ > "$ORG_DIR/.enrolled"
  fi

  generate_channel_block

  log "starting orderers, CouchDB, peers and the cli container"
  dc up -d orderer0.itb.local orderer0.regulator.local orderer0.univb.local \
    couchdb0.itb.local couchdb0.regulator.local couchdb0.univb.local \
    peer0.itb.local peer0.regulator.local peer0.univb.local cli

  join_orderers
  join_peers

  log "network is up. Next: network/network.sh deploy-cc"
  info "orderers  localhost:7050 8050 9050   (admin 7053 8053 9053)"
  info "peers     localhost:7051 8051 9051   CAs localhost:7054 8054 9054"
  info "crypto    $ORG_DIR/peerOrganizations/<domain>/users/<user>/{msp,tls}"
}

# ----------------------------------------------------------- deploy-cc -------
committed_sequence() { # prints the committed sequence, or nothing
  cli_as itb "$(admin_of itb)" peer lifecycle chaincode querycommitted \
    --channelID "$CHANNEL" --name "$CC_NAME" 2>/dev/null \
    | sed -n 's/.*Sequence: \([0-9][0-9]*\).*/\1/p' | head -n 1 || true
}

installed_id() { # ORG -> package ID installed on that org's peer for our label
  cli_as "$1" "$(admin_of "$1")" peer lifecycle chaincode queryinstalled 2>/dev/null \
    | sed -n "s/^Package ID: \\(.*\\), Label: $CC_LABEL\$/\\1/p" | head -n 1 || true
}

make_package() { # ORG -> writes channel-artifacts/<name>-<org>.tgz
  local org=$1 tmp
  tmp="$(mktemp -d)"
  # Each org's package points at its own chaincode container.
  printf '{"address":"cc-diploma-registry-%s.local:%s","dial_timeout":"10s","tls_required":false}\n' \
    "$org" "$CC_PORT" > "$tmp/connection.json"
  printf '{"type":"ccaas","label":"%s"}\n' "$CC_LABEL" > "$tmp/metadata.json"
  COPYFILE_DISABLE=1 tar -C "$tmp" -czf "$tmp/code.tar.gz" connection.json
  COPYFILE_DISABLE=1 tar -C "$tmp" -czf "$ART_DIR/$CC_NAME-$org.tgz" metadata.json code.tar.gz
  rm -rf "$tmp"
}

cmd_deploy_cc() {
  preflight
  require_cli
  local org id i seq
  [ -f "$REPO_DIR/chaincode/Dockerfile" ] \
    || die "chaincode/Dockerfile not found. The chaincode image is built from it (build context: repo root)."
  [ -f "$REPO_DIR/chaincode/collections_config.json" ] \
    || die "chaincode/collections_config.json not found; it is required by the private data design."
  for org in $ORGS; do
    cli_as "$org" "$(admin_of "$org")" peer channel list 2>&1 | grep -qx "$CHANNEL" \
      || die "peer0.$(domain_of "$org") has not joined '$CHANNEL'. Run: network/network.sh up"
    docker exec "peer0.$(domain_of "$org")" test -x /opt/hyperledger/ccaas_builder/bin/detect \
      || die "peer0.$(domain_of "$org") has no ccaas external builder at /opt/hyperledger/ccaas_builder (wrong peer image?)"
  done

  seq="$(committed_sequence)"
  if [ -n "$seq" ] && [ "$seq" -gt "$CC_SEQUENCE" ]; then
    die "committed sequence is $seq but CC_SEQUENCE=$CC_SEQUENCE in network/.env. Raise CC_VERSION/CC_SEQUENCE."
  fi

  log "building the chaincode image ${CC_IMAGE}:${CC_VERSION} (chaincode/Dockerfile)"
  dc --profile cc build cc-itb || die "chaincode image build failed"

  : > "$CC_ENV_FILE.tmp"
  for org in $ORGS; do
    id="$(installed_id "$org")"
    if [ -z "$id" ]; then
      log "installing $CC_LABEL on peer0.$(domain_of "$org")"
      make_package "$org"
      cli_as "$org" "$(admin_of "$org")" peer lifecycle chaincode install "/channel-artifacts/$CC_NAME-$org.tgz" 2>&1 \
        | sed 's/^/    /' >&2 || true
      i=0
      while [ -z "$id" ]; do
        id="$(installed_id "$org")"
        i=$((i + 1))
        [ -n "$id" ] || [ "$i" -lt 15 ] || die "install on $org did not register package label $CC_LABEL"
        [ -n "$id" ] || sleep 2
      done
    else
      info "package already installed on $org"
    fi
    printf 'CC_ID_%s=%s\n' "$(echo "$org" | tr '[:lower:]' '[:upper:]')" "$id" >> "$CC_ENV_FILE.tmp"
  done
  mv "$CC_ENV_FILE.tmp" "$CC_ENV_FILE"

  log "starting chaincode containers (one per org)"
  dc --profile cc up -d cc-itb cc-regulator cc-univb
  sleep 3
  for org in $ORGS; do
    container_running "cc-diploma-registry-$org.local" \
      || die "cc-diploma-registry-$org.local is not running. Check: docker logs cc-diploma-registry-$org.local"
  done

  if [ "$seq" = "$CC_SEQUENCE" ]; then
    info "chaincode $CC_NAME sequence $seq is already committed"
  else
    for org in $ORGS; do
      id="$(grep "^CC_ID_$(echo "$org" | tr '[:lower:]' '[:upper:]')=" "$CC_ENV_FILE" | cut -d= -f2-)"
      if cli_as "$org" "$(admin_of "$org")" peer lifecycle chaincode queryapproved \
           --channelID "$CHANNEL" --name "$CC_NAME" --sequence "$CC_SEQUENCE" 2>&1 | grep -q "$id"; then
        info "$org already approved sequence $CC_SEQUENCE"
        continue
      fi
      log "approving for $(msp_of "$org")"
      local -a oflags=()
      local line
      while IFS= read -r line; do oflags+=("$line"); done < <(orderer_flags "$org")
      cli_as "$org" "$(admin_of "$org")" peer lifecycle chaincode approveformyorg \
        "${oflags[@]}" --channelID "$CHANNEL" --name "$CC_NAME" --version "$CC_VERSION" \
        --package-id "$id" --sequence "$CC_SEQUENCE" \
        --signature-policy "$CC_POLICY" --collections-config "$CC_COLLECTIONS" 2>&1 \
        | sed 's/^/    /' >&2 || die "approve failed for $org"
    done

    log "committing the definition (approvals from all three orgs)"
    local -a oflags=() pflags=()
    local line
    while IFS= read -r line; do oflags+=("$line"); done < <(orderer_flags itb)
    while IFS= read -r line; do pflags+=("$line"); done < <(peer_conn_flags itb regulator univb)
    cli_as itb "$(admin_of itb)" peer lifecycle chaincode commit \
      "${oflags[@]}" "${pflags[@]}" --channelID "$CHANNEL" --name "$CC_NAME" \
      --version "$CC_VERSION" --sequence "$CC_SEQUENCE" \
      --signature-policy "$CC_POLICY" --collections-config "$CC_COLLECTIONS" 2>&1 \
      | sed 's/^/    /' >&2 || die "commit failed (check approvals: network/network.sh status)"
  fi

  log "deployed $CC_NAME $CC_VERSION sequence $CC_SEQUENCE. Next: scripts/smoke.sh"
  cli_as itb "$(admin_of itb)" peer lifecycle chaincode querycommitted \
    --channelID "$CHANNEL" --name "$CC_NAME" 2>&1 | sed 's/^/    /' >&2 || true
}

# -------------------------------------------------------------- status -------
cmd_status() {
  preflight
  log "containers"
  dc --profile cc ps -a --format 'table {{.Name}}\t{{.State}}\t{{.Status}}' 2>&1 | sed 's/^/    /' >&2 || true
  if ! cli_running; then
    warn "cli container is not running; the network is not up"
    return 0
  fi
  local org
  log "orderers (channel participation API)"
  for org in $ORGS; do
    if container_running "orderer0.$(domain_of "$org")"; then
      printf '    orderer0.%s: ' "$(domain_of "$org")" >&2
      osnadmin "$org" list --channelID "$CHANNEL" 2>&1 | tr -d '\n ' | cut -c1-160 >&2 || true
      echo >&2
    else
      printf '    orderer0.%s: DOWN\n' "$(domain_of "$org")" >&2
    fi
  done
  log "peers (channels joined, ccaas builder present)"
  for org in $ORGS; do
    if container_running "peer0.$(domain_of "$org")"; then
      printf '    peer0.%s: channels=[%s] ccaas_builder=%s\n' "$(domain_of "$org")" \
        "$(cli_as "$org" "$(admin_of "$org")" peer channel list 2>&1 | grep -v -e 'Channels peers' -e '^$' | tr '\n' ' ' || true)" \
        "$(docker exec "peer0.$(domain_of "$org")" test -x /opt/hyperledger/ccaas_builder/bin/detect && echo yes || echo NO)" >&2
    else
      printf '    peer0.%s: DOWN\n' "$(domain_of "$org")" >&2
    fi
  done
  log "committed chaincode"
  cli_as itb "$(admin_of itb)" peer lifecycle chaincode querycommitted --channelID "$CHANNEL" 2>&1 | sed 's/^/    /' >&2 || true
}

# ---------------------------------------------------------------- down -------
cmd_down() {
  preflight
  log "removing containers and volumes of project '${COMPOSE_PROJECT_NAME}'"
  dc --profile cc down -v --remove-orphans
  log "removing generated crypto and channel artifacts"
  case "$ORG_DIR" in */network/organizations) rm -rf "$ORG_DIR" ;; *) die "refusing to remove unexpected path $ORG_DIR" ;; esac
  case "$ART_DIR" in */network/channel-artifacts) rm -rf "$ART_DIR" ;; *) die "refusing to remove unexpected path $ART_DIR" ;; esac
  log "down. (The built image ${CC_IMAGE}:${CC_VERSION} was kept; remove it with: docker rmi ${CC_IMAGE}:${CC_VERSION})"
}

case "${1:-}" in
  up)        cmd_up ;;
  deploy-cc) cmd_deploy_cc ;;
  status)    cmd_status ;;
  down)      cmd_down ;;
  -h|--help|help|"") usage ;;
  *) usage >&2; die "unknown command '$1'" ;;
esac
