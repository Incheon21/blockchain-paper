# Chaincode-as-a-Service image for the diploma registry.
#
# Build context is the REPOSITORY ROOT, because the chaincode module depends on
# ../attestation through a go.mod replace directive:
#
#   docker build -f chaincode/Dockerfile -t diploma-registry-cc:dev .
#
# Runtime configuration (all environment variables):
#   CHAINCODE_SERVER_ADDRESS  listen address, normally 0.0.0.0:9999
#   CHAINCODE_ID              package ID from `peer lifecycle chaincode queryinstalled`
#   CHAINCODE_TLS_DISABLED    true for a local test; otherwise
#   CHAINCODE_TLS_KEY_FILE, CHAINCODE_TLS_CERT_FILE, CHAINCODE_CLIENT_CA_CERT_FILE
#
# Keep the Go version equal to the `go` line in chaincode/go.mod and attestation/go.mod.
FROM golang:1.26 AS build
WORKDIR /src
COPY attestation/ attestation/
COPY chaincode/go.mod chaincode/go.sum chaincode/
RUN cd chaincode && go mod download
COPY chaincode/ chaincode/
RUN cd chaincode && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/diploma-registry .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/diploma-registry /diploma-registry
USER nonroot
EXPOSE 9999
ENV CHAINCODE_SERVER_ADDRESS=0.0.0.0:9999
ENTRYPOINT ["/diploma-registry"]
