#!/bin/sh
# Build a Chaincode-as-a-Service package (<label>.tar.gz) for `peer lifecycle
# chaincode install`. The package holds only connection.json and metadata.json:
# the chaincode code runs in its own container, built from chaincode/Dockerfile.
#
# Usage: package.sh <output-dir> [peer-org-name]
#
# Environment (the values go into connection.json; TLS fields take file CONTENTS
# as a PEM string with newlines escaped, or leave TLS off for a local test):
#   CC_ADDRESS              host:port the peer dials, e.g. cc-diploma-registry-itb.local:9999
#   CC_TLS_REQUIRED         true|false   (default false)
#   CC_CLIENT_AUTH_REQUIRED true|false   (default false)
#   CC_CLIENT_KEY, CC_CLIENT_CERT, CC_ROOT_CERT   PEM strings (default empty)
#   CC_LABEL                package label (default diploma-registry)
#
# The package ID printed by `peer lifecycle chaincode queryinstalled` is what
# the container needs as CHAINCODE_ID.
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
# Plain sed substitution (no envsubst dependency). Values must not contain '|'.
sed -e "s|\${CC_ADDRESS}|$CC_ADDRESS|" \
    -e "s|\${CC_TLS_REQUIRED}|$CC_TLS_REQUIRED|" \
    -e "s|\${CC_CLIENT_AUTH_REQUIRED}|$CC_CLIENT_AUTH_REQUIRED|" \
    -e "s|\${CC_CLIENT_KEY}|$CC_CLIENT_KEY|" \
    -e "s|\${CC_CLIENT_CERT}|$CC_CLIENT_CERT|" \
    -e "s|\${CC_ROOT_CERT}|$CC_ROOT_CERT|" \
    "$here/connection.json.tmpl" > "$work/connection.json"
sed -e "s|\"label\": \"[^\"]*\"|\"label\": \"$label\"|" "$here/metadata.json" > "$work/metadata.json"
# Fabric expects code.tar.gz (containing connection.json) inside the package.
(cd "$work" && COPYFILE_DISABLE=1 tar -czf code.tar.gz connection.json && rm connection.json && COPYFILE_DISABLE=1 tar -czf "$out/$label.tar.gz" code.tar.gz metadata.json)
echo "wrote $out/$label.tar.gz"
