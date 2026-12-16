# shellcheck shell=bash
# Shared helpers for network/network.sh and scripts/smoke.sh. Source, don't run.
# Bash 3.2 compatible (macOS default).

NET_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
REPO_DIR="$(cd "$NET_DIR/.." && pwd)"
ORG_DIR="$NET_DIR/organizations"
ART_DIR="$NET_DIR/channel-artifacts"
CC_ENV_FILE="$ART_DIR/cc.env"

# shellcheck disable=SC1091
set -a; . "$NET_DIR/.env"; set +a
HOST_UID="$(id -u)"; HOST_GID="$(id -g)"; export HOST_UID HOST_GID

CHANNEL=diplomas
CC_LABEL="${CC_NAME}_${CC_VERSION}"
# D2 (contracts/chaincode-api.md): Regulator plus at least one issuer org.
CC_POLICY="AND('RegulatorMSP.peer',OR('ITBMSP.peer','UnivBMSP.peer'))"
CC_COLLECTIONS=/chaincode/collections_config.json   # inside the cli container
ORGS="itb regulator univb"
TOOLS_IMAGE="hyperledger/fabric-tools:${FABRIC_VERSION}"
CA_IMAGE="hyperledger/fabric-ca:${FABRIC_CA_VERSION}"
NETWORK_NAME=fabric_diplomas

log()  { printf '==> %s\n' "$*" >&2; }
info() { printf '    %s\n' "$*" >&2; }
warn() { printf 'WARN: %s\n' "$*" >&2; }
die()  { printf 'ERROR: %s\n' "$*" >&2; exit 1; }

# ---- per-org constants (contracts/identities.md) -----------------------------
msp_of()        { case $1 in itb) echo ITBMSP;; regulator) echo RegulatorMSP;; univb) echo UnivBMSP;; *) die "unknown org '$1'";; esac; }
domain_of()     { echo "$1.local"; }
peer_port()     { case $1 in itb) echo 7051;; regulator) echo 8051;; univb) echo 9051;; *) die "unknown org '$1'";; esac; }
orderer_port()  { case $1 in itb) echo 7050;; regulator) echo 8050;; univb) echo 9050;; *) die "unknown org '$1'";; esac; }
admin_port()    { case $1 in itb) echo 7053;; regulator) echo 8053;; univb) echo 9053;; *) die "unknown org '$1'";; esac; }
ca_port()       { case $1 in itb) echo 7054;; regulator) echo 8054;; univb) echo 9054;; *) die "unknown org '$1'";; esac; }
org_of_msp()    { case $1 in ITBMSP) echo itb;; RegulatorMSP) echo regulator;; UnivBMSP) echo univb;; *) die "unknown MSP '$1'";; esac; }
users_of() {
  case $1 in
    itb)       echo "itb-registrar:registrar itb-issuerAdmin:issuerAdmin itb-reader:reader";;
    regulator) echo "regulator-governanceAdmin:governanceAdmin";;
    univb)     echo "univb-registrar:registrar univb-issuerAdmin:issuerAdmin";;
    *) die "unknown org '$1'";;
  esac
}
admin_of()      { echo "Admin@$(domain_of "$1")"; }
cli_org_dir()   { echo "/organizations/peerOrganizations/$(domain_of "$1")"; }

# ---- docker / compose --------------------------------------------------------
preflight() {
  command -v docker >/dev/null 2>&1 || die "docker is not installed (see: sh scripts/doctor.sh)"
  docker compose version >/dev/null 2>&1 || die "the Docker Compose v2 plugin is missing (docker compose version failed)"
  docker info >/dev/null 2>&1 || die "the Docker daemon is not reachable. Start Docker (Docker Desktop, or 'colima start') and check 'docker info', then retry."
}

dc() {
  if [ -f "$CC_ENV_FILE" ]; then
    docker compose --project-directory "$NET_DIR" -f "$NET_DIR/docker-compose.yaml" \
      --env-file "$NET_DIR/.env" --env-file "$CC_ENV_FILE" "$@"
  else
    docker compose --project-directory "$NET_DIR" -f "$NET_DIR/docker-compose.yaml" \
      --env-file "$NET_DIR/.env" "$@"
  fi
}

container_running() { [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null || true)" = "true" ]; }

cli_running() { container_running cli; }
require_cli() { cli_running || die "the 'cli' container is not running. Run: network/network.sh up"; }

cli_exec() { docker exec cli "$@"; }

# cli_as ORG USER COMMAND...  run a command in the cli container as USER of ORG
# (USER is a directory under users/, e.g. Admin@itb.local or itb-registrar).
# The CLI connects to ORG's own peer unless CLI_VIA names another org, which
# lets a user of one org act through a different org's peer (used by the
# failure drill, where the user's own peer is stopped).
cli_as() {
  local org=$1 user=$2 via d vd
  shift 2
  via="${CLI_VIA:-$org}"
  d="$(cli_org_dir "$org")"
  vd="$(domain_of "$via")"
  docker exec \
    -e CORE_PEER_LOCALMSPID="$(msp_of "$org")" \
    -e CORE_PEER_ADDRESS="peer0.$vd:$(peer_port "$via")" \
    -e CORE_PEER_TLS_ENABLED=true -e FABRIC_LOGGING_SPEC="${CLI_LOGGING:-WARNING}" \
    -e CORE_PEER_TLS_ROOTCERT_FILE="$(cli_org_dir "$via")/peers/peer0.$vd/tls/ca.crt" \
    -e CORE_PEER_MSPCONFIGPATH="$d/users/$user/msp" \
    cli "$@"
}

# Orderer connection flags (an org's own orderer) as a space-free word list.
orderer_flags() { # ORG
  local d; d="$(domain_of "$1")"
  printf '%s\n' -o "orderer0.$d:$(orderer_port "$1")" \
    --ordererTLSHostnameOverride "orderer0.$d" --tls \
    --cafile "$(cli_org_dir "$1")/orderers/orderer0.$d/tls/ca.crt"
}

peer_conn_flags() { # ORG...
  local o d
  for o in "$@"; do
    d="$(domain_of "$o")"
    printf '%s\n' --peerAddresses "peer0.$d:$(peer_port "$o")" \
      --tlsRootCertFiles "$(cli_org_dir "$o")/peers/peer0.$d/tls/ca.crt"
  done
}

# ---- channel participation API (osnadmin) ------------------------------------
osnadmin() { # ORG ARGS...
  local org=$1 d
  shift
  d="$(domain_of "$org")"
  cli_exec osnadmin channel "$@" \
    -o "orderer0.$d:$(admin_port "$org")" \
    --ca-file /organizations/tls-ca-bundle.pem \
    --client-cert "$(cli_org_dir "$org")/orderers/orderer0.$d/tls/server.crt" \
    --client-key "$(cli_org_dir "$org")/orderers/orderer0.$d/tls/server.key"
}

# ---- chaincode helpers (used by network.sh and smoke.sh) ----------------------
# cc_invoke ORG USER "ENDORSER_ORGS" CTOR_JSON [TRANSIENT_JSON]
# Submits through the CLI, endorsed by the listed orgs' peers, ordered by ORG's
# own orderer. Prints the CLI output; returns its exit status.
cc_invoke() {
  local org=$1 user=$2 endorsers=$3 ctor=$4 transient=${5:-}
  local -a args=()
  local line
  while IFS= read -r line; do args+=("$line"); done < <(orderer_flags "${CLI_VIA:-$org}")
  # shellcheck disable=SC2086
  while IFS= read -r line; do args+=("$line"); done < <(peer_conn_flags $endorsers)
  if [ -n "$transient" ]; then args+=(--transient "$transient"); fi
  # info level: the CLI prints "Chaincode invoke successful" at INFO, and --waitForEvent makes it report
  # the real commit status (without it the CLI returns before commit and an invalid tx looks successful).
  CLI_LOGGING=info cli_as "$org" "$user" peer chaincode invoke --waitForEvent --waitForEventTimeout 60s "${args[@]}" -C "$CHANNEL" -n "$CC_NAME" -c "$ctor" 2>&1
}

# cc_query ORG USER CTOR_JSON  (evaluate on ORG's own peer; no ordering)
cc_query() {
  cli_as "$1" "$2" peer chaincode query -C "$CHANNEL" -n "$CC_NAME" -c "$3" 2>&1
}

ctor() { # FUNCTION ARGS...   -> {"function":"F","Args":["a","b"]}
  local fn=$1 out a sep=""
  shift
  out="{\"function\":\"$fn\",\"Args\":["
  for a in "$@"; do out="$out$sep\"$a\""; sep=","; done
  printf '%s]}' "$out"
}
