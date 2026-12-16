#!/bin/sh
# Enroll every identity of ONE org against its Fabric CA. Runs inside a
# fabric-ca-client container (see scripts/lib.sh: enroll_org), never on the host.
#
# Inputs (environment): ORG DOMAIN MSPID CA_PORT CA_ADMIN_USER CA_ADMIN_PASS
#   USERS = space separated "name:role" application identities.
# Mounts: /organizations (read-write), this script directory.
#
# Output layout (contracts/identities.md):
#   peerOrganizations/<domain>/msp                      org MSP (+ NodeOU config)
#   peerOrganizations/<domain>/{ca,tlsca}               root CA certs
#   peerOrganizations/<domain>/peers/peer0.<domain>/{msp,tls}
#   peerOrganizations/<domain>/orderers/orderer0.<domain>/{msp,tls}
#   peerOrganizations/<domain>/users/<user>/{msp,tls}
# One CA per org issues both enrollment and TLS certificates, so the org root CA
# doubles as the TLS root. Passwords are dev-only: "<name>pw".
set -eu

: "${ORG:?}" "${DOMAIN:?}" "${MSPID:?}" "${CA_PORT:?}" "${CA_ADMIN_USER:?}" "${CA_ADMIN_PASS:?}"
USERS="${USERS:-}"

BASE="${ORG_BASE:-/organizations}"   # native runs (native-fabric/) point this at a host directory
O="$BASE/peerOrganizations/$DOMAIN"
CAHOME="$BASE/fabric-ca/$ORG"
TLSCERT="$CAHOME/tls-cert.pem"     # the CA server's own TLS certificate
CAROOT="$CAHOME/ca-cert.pem"       # the CA root (enrollment + TLS issuer)
CA_ADDR="${CA_HOST:-ca.$DOMAIN}:$CA_PORT"   # native runs use localhost (it is in the CA TLS cert SANs)
CANAME="ca-$ORG"
ADMINMSP="$CAHOME/client-admin/msp"
ADMINLOG="${TMPDIR:-/tmp}/ca-admin-$ORG.$$.log"   # per org: native runs enroll the orgs in parallel in one /tmp

log() { printf '  [%s] %s\n' "$ORG" "$*"; }

# --- wait for the CA and enroll its bootstrap admin ---------------------------
i=0
while [ ! -f "$CAROOT" ] || [ ! -f "$TLSCERT" ]; do
  i=$((i + 1))
  [ "$i" -le 30 ] || { echo "ERROR: CA $CA_ADDR did not write $CAROOT / $TLSCERT" >&2; exit 1; }
  sleep 1
done

i=0
until fabric-ca-client enroll -u "https://$CA_ADMIN_USER:$CA_ADMIN_PASS@$CA_ADDR" \
      --caname "$CANAME" --mspdir "$ADMINMSP" --tls.certfiles "$TLSCERT" >"$ADMINLOG" 2>&1; do
  i=$((i + 1))
  if [ "$i" -ge 30 ]; then
    echo "ERROR: cannot enroll the bootstrap admin at $CA_ADDR:" >&2
    cat "$ADMINLOG" >&2
    exit 1
  fi
  sleep 2
done
log "bootstrap admin enrolled"

# --- helpers ------------------------------------------------------------------
# retry CMD...: run up to 5 times (the CA may be briefly unreachable while the
# machine is busy); the last output is left in $RETRY_OUT.
retry() {
  attempt=0
  while :; do
    if RETRY_OUT=$("$@" 2>&1); then return 0; fi
    attempt=$((attempt + 1))
    case $RETRY_OUT in *"already registered"*) return 0 ;; esac
    [ "$attempt" -lt 5 ] || return 1
    sleep 3
  done
}

# register NAME TYPE [ATTRS]; "already registered" is fine (re-runs).
register() {
  name=$1; type=$2; attrs=${3:-}
  if [ -n "$attrs" ]; then
    retry fabric-ca-client register --caname "$CANAME" -u "https://$CA_ADDR" --mspdir "$ADMINMSP" \
      --tls.certfiles "$TLSCERT" --id.name "$name" --id.secret "${name}pw" --id.type "$type" \
      --id.attrs "$attrs" || { echo "ERROR: register $name failed: $RETRY_OUT" >&2; exit 1; }
  else
    retry fabric-ca-client register --caname "$CANAME" -u "https://$CA_ADDR" --mspdir "$ADMINMSP" \
      --tls.certfiles "$TLSCERT" --id.name "$name" --id.secret "${name}pw" --id.type "$type" \
      || { echo "ERROR: register $name failed: $RETRY_OUT" >&2; exit 1; }
  fi
}

write_nodeou() { # DEST_DIR
  cat > "$1/config.yaml" <<YAML
NodeOUs:
  Enable: true
  ClientOUIdentifier:
    Certificate: cacerts/ca.$DOMAIN-cert.pem
    OrganizationalUnitIdentifier: client
  PeerOUIdentifier:
    Certificate: cacerts/ca.$DOMAIN-cert.pem
    OrganizationalUnitIdentifier: peer
  AdminOUIdentifier:
    Certificate: cacerts/ca.$DOMAIN-cert.pem
    OrganizationalUnitIdentifier: admin
  OrdererOUIdentifier:
    Certificate: cacerts/ca.$DOMAIN-cert.pem
    OrganizationalUnitIdentifier: orderer
YAML
}

# normalize_msp DIR: single stable root-CA file name, tlscacerts, NodeOU config.
normalize_msp() {
  d=$1
  mkdir -p "$d/cacerts" "$d/tlscacerts"
  rm -f "$d"/cacerts/*.pem "$d"/tlscacerts/*.pem
  cp "$CAROOT" "$d/cacerts/ca.$DOMAIN-cert.pem"
  cp "$CAROOT" "$d/tlscacerts/tlsca.$DOMAIN-cert.pem"
  write_nodeou "$d"
}

# enroll_msp NAME DEST_MSP_DIR
enroll_msp() {
  retry fabric-ca-client enroll -u "https://$1:${1}pw@$CA_ADDR" --caname "$CANAME" \
    --mspdir "$2" --tls.certfiles "$TLSCERT" \
    || { echo "ERROR: enroll $1 (msp) failed: $RETRY_OUT" >&2; exit 1; }
  normalize_msp "$2"
}

# enroll_tls NAME HOSTS DEST_TLS_DIR PREFIX   (PREFIX: server|client)
enroll_tls() {
  tmp=$(mktemp -d)
  retry fabric-ca-client enroll -u "https://$1:${1}pw@$CA_ADDR" --caname "$CANAME" \
    --enrollment.profile tls --csr.hosts "$2" --mspdir "$tmp" --tls.certfiles "$TLSCERT" \
    || { echo "ERROR: enroll $1 (tls) failed: $RETRY_OUT" >&2; rm -rf "$tmp"; exit 1; }
  mkdir -p "$3"
  cp "$tmp/signcerts/cert.pem" "$3/$4.crt"
  cp "$(ls "$tmp"/keystore/* | head -n 1)" "$3/$4.key"
  cp "$CAROOT" "$3/ca.crt"
  rm -rf "$tmp"
}

# --- org-level MSP and root certs ---------------------------------------------
mkdir -p "$O/msp" "$O/ca" "$O/tlsca"
normalize_msp "$O/msp"
cp "$CAROOT" "$O/ca/ca.$DOMAIN-cert.pem"
cp "$CAROOT" "$O/tlsca/tlsca.$DOMAIN-cert.pem"

# --- node and user identities -------------------------------------------------
PEER="peer0.$DOMAIN"
ORDERER="orderer0.$DOMAIN"
ADMIN="${ORG}-admin"            # CA id; its directory is users/Admin@<domain>
ADMINDIR="Admin@$DOMAIN"

register "$PEER" peer
register "$ORDERER" orderer
register "$ADMIN" admin
for u in $USERS; do
  register "${u%%:*}" client "role=${u#*:}:ecert"
done
log "identities registered"

enroll_msp "$PEER" "$O/peers/$PEER/msp"
enroll_tls "$PEER" "$PEER,localhost" "$O/peers/$PEER/tls" server
enroll_msp "$ORDERER" "$O/orderers/$ORDERER/msp"
enroll_tls "$ORDERER" "$ORDERER,localhost" "$O/orderers/$ORDERER/tls" server
enroll_msp "$ADMIN" "$O/users/$ADMINDIR/msp"
enroll_tls "$ADMIN" "localhost" "$O/users/$ADMINDIR/tls" client
for u in $USERS; do
  n=${u%%:*}
  enroll_msp "$n" "$O/users/$n/msp"
  enroll_tls "$n" "localhost" "$O/users/$n/tls" client
done
log "peer, orderer, admin and application identities enrolled"
