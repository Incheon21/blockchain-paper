#!/bin/sh
# bikin paket ccaas (<label>.tar.gz) buat `peer lifecycle chaincode install`. isinya cuma
# connection.json sama metadata.json, kode chaincode-nya jalan di container sendiri.
#
# cara pake: package.sh <output-dir> [peer-org-name]
#
# env (masuk ke connection.json, field tls isinya teks pem yang newline-nya di-escape):
#   CC_ADDRESS              host:port yang dihubungin peer
#   CC_TLS_REQUIRED         true|false   (default false)
#   CC_CLIENT_AUTH_REQUIRED true|false   (default false)
#   CC_CLIENT_KEY, CC_CLIENT_CERT, CC_ROOT_CERT   teks pem (default kosong)
#   CC_LABEL                label paket (default diploma-registry)
#
# package id dari queryinstalled nanti dipake container jadi CHAINCODE_ID
set -eu
out="${1:?usage: package.sh <output-dir>}"
here="$(cd "$(dirname "$0")" && pwd)"
label="${CC_LABEL:-diploma-registry}"
: "${CC_ADDRESS:?set CC_ADDRESS, e.g. cc-diploma-registry-itb.local:9999}"
export CC_ADDRESS
export CC_TLS_REQUIRED="${CC_TLS_REQUIRED:-false}"
export CC_CLIENT_AUTH_REQUIRED="${CC_CLIENT_AUTH_REQUIRED:-false}"
export CC_CLIENT_KEY="${CC_CLIENT_KEY:-}" CC_CLIENT_CERT="${CC_CLIENT_CERT:-}" CC_ROOT_CERT="${CC_ROOT_CERT:-}"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$out"
# pake sed biasa, jadi nilainya ga boleh ada '|'
sed -e "s|\${CC_ADDRESS}|$CC_ADDRESS|" \
  -e "s|\${CC_TLS_REQUIRED}|$CC_TLS_REQUIRED|" \
  -e "s|\${CC_CLIENT_AUTH_REQUIRED}|$CC_CLIENT_AUTH_REQUIRED|" \
  -e "s|\${CC_CLIENT_KEY}|$CC_CLIENT_KEY|" \
  -e "s|\${CC_CLIENT_CERT}|$CC_CLIENT_CERT|" \
  -e "s|\${CC_ROOT_CERT}|$CC_ROOT_CERT|" \
  "$here/connection.json.tmpl" >"$work/connection.json"
sed -e "s|\"label\": \"[^\"]*\"|\"label\": \"$label\"|" "$here/metadata.json" >"$work/metadata.json"
# fabric maunya ada code.tar.gz isi connection.json di dalem paketnya
(cd "$work" && COPYFILE_DISABLE=1 tar -czf code.tar.gz connection.json && rm connection.json && COPYFILE_DISABLE=1 tar -czf "$out/$label.tar.gz" code.tar.gz metadata.json)
echo "wrote $out/$label.tar.gz"
