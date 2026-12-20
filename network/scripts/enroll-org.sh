#!/bin/sh
# enroll semua identitas SATU org ke ca-nya. jalannya di dalem container fabric-ca-client.
#
# env: ORG DOMAIN MSPID CA_PORT CA_ADMIN_USER CA_ADMIN_PASS
#   USERS = "nama:role" dipisah spasi
#
# hasilnya:
#   peerOrganizations/<domain>/msp                      msp org
#   peerOrganizations/<domain>/{ca,tlsca}               root ca
#   peerOrganizations/<domain>/peers/peer0.<domain>/{msp,tls}
#   peerOrganizations/<domain>/orderers/orderer0.<domain>/{msp,tls}
#   peerOrganizations/<domain>/users/<user>/{msp,tls}
# satu ca per org buat enrollment sekaligus tls. password dev: "<nama>pw"
set -eu

: "${ORG:?}" "${DOMAIN:?}" "${MSPID:?}" "${CA_PORT:?}" "${CA_ADMIN_USER:?}" "${CA_ADMIN_PASS:?}"
USERS="${USERS:-}"

BASE="${ORG_BASE:-/organizations}" # kalo native diisi folder di host
O="$BASE/peerOrganizations/$DOMAIN"
CAHOME="$BASE/fabric-ca/$ORG"
TLSCERT="$CAHOME/tls-cert.pem"            # sertifikat tls punya server ca
CAROOT="$CAHOME/ca-cert.pem"              # root ca
CA_ADDR="${CA_HOST:-ca.$DOMAIN}:$CA_PORT" # kalo native pake localhost
CANAME="ca-$ORG"
ADMINMSP="$CAHOME/client-admin/msp"
ADMINLOG="${TMPDIR:-/tmp}/ca-admin-$ORG.$$.log" # per org, soalnya kalo native tiga org enroll barengan di /tmp yang sama

log() { printf '  [%s] %s\n' "$ORG" "$*"; }

# tunggu ca siap terus enroll admin-nya
i=0
while [ ! -f "$CAROOT" ] || [ ! -f "$TLSCERT" ]; do
  i=$((i + 1))
  [ "$i" -le 30 ] || {
    echo "ERROR: CA $CA_ADDR did not write $CAROOT / $TLSCERT" >&2; exit 1
  }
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

# retry CMD...: coba maksimal 5 kali, output terakhir disimpen di $RETRY_OUT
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

# register NAMA TIPE [ATTRS], kalo udah terdaftar ga masalah
register() {
  name=$1
  type=$2
  attrs=${3:-}
  if [ -n "$attrs" ]; then
    retry fabric-ca-client register --caname "$CANAME" -u "https://$CA_ADDR" --mspdir "$ADMINMSP" \
      --tls.certfiles "$TLSCERT" --id.name "$name" --id.secret "${name}pw" --id.type "$type" \
      --id.attrs "$attrs" || {
        echo "ERROR: register $name failed: $RETRY_OUT" >&2; exit 1
      }
  else
    retry fabric-ca-client register --caname "$CANAME" -u "https://$CA_ADDR" --mspdir "$ADMINMSP" \
      --tls.certfiles "$TLSCERT" --id.name "$name" --id.secret "${name}pw" --id.type "$type" ||
      {
        echo "ERROR: register $name failed: $RETRY_OUT" >&2; exit 1
      }
  fi
}

write_nodeou() { # FOLDER_TUJUAN
  cat >"$1/config.yaml" <<YAML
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

# normalize_msp DIR: rapiin nama file root ca, tlscacerts, sama config NodeOU
normalize_msp() {
  d=$1
  mkdir -p "$d/cacerts" "$d/tlscacerts"
  rm -f "$d"/cacerts/*.pem "$d"/tlscacerts/*.pem
  cp "$CAROOT" "$d/cacerts/ca.$DOMAIN-cert.pem"
  cp "$CAROOT" "$d/tlscacerts/tlsca.$DOMAIN-cert.pem"
  write_nodeou "$d"
}

# enroll_msp NAMA FOLDER_MSP
enroll_msp() {
  retry fabric-ca-client enroll -u "https://$1:${1}pw@$CA_ADDR" --caname "$CANAME" \
    --mspdir "$2" --tls.certfiles "$TLSCERT" ||
    {
      echo "ERROR: enroll $1 (msp) failed: $RETRY_OUT" >&2; exit 1
    }
  normalize_msp "$2"
}

# enroll_tls NAMA HOSTS FOLDER_TLS PREFIX   (PREFIX: server|client)
enroll_tls() {
  tmp=$(mktemp -d)
  retry fabric-ca-client enroll -u "https://$1:${1}pw@$CA_ADDR" --caname "$CANAME" \
    --enrollment.profile tls --csr.hosts "$2" --mspdir "$tmp" --tls.certfiles "$TLSCERT" ||
    {
      echo "ERROR: enroll $1 (tls) failed: $RETRY_OUT" >&2
      rm -rf "$tmp"; exit 1
    }
  mkdir -p "$3"
  cp "$tmp/signcerts/cert.pem" "$3/$4.crt"
  cp "$(ls "$tmp"/keystore/* | head -n 1)" "$3/$4.key"
  cp "$CAROOT" "$3/ca.crt"
  rm -rf "$tmp"
}

# msp org sama root cert
mkdir -p "$O/msp" "$O/ca" "$O/tlsca"
normalize_msp "$O/msp"
cp "$CAROOT" "$O/ca/ca.$DOMAIN-cert.pem"
cp "$CAROOT" "$O/tlsca/tlsca.$DOMAIN-cert.pem"

# identitas node sama user
PEER="peer0.$DOMAIN"
ORDERER="orderer0.$DOMAIN"
ADMIN="${ORG}-admin" # id di ca, foldernya users/Admin@<domain>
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
