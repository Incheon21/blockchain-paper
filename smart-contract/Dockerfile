# image chaincode (ccaas). context-nya ROOT REPO soalnya go.mod pake replace ke ../attestation:
#
#   docker build -f smart-contract/Dockerfile -t diploma-registry-cc:dev .
#
# env pas jalan:
#   CHAINCODE_SERVER_ADDRESS  biasanya 0.0.0.0:9999
#   CHAINCODE_ID              package id dari `peer lifecycle chaincode queryinstalled`
#   CHAINCODE_TLS_DISABLED    true buat tes lokal, kalo engga isi
#   CHAINCODE_TLS_KEY_FILE, CHAINCODE_TLS_CERT_FILE, CHAINCODE_CLIENT_CA_CERT_FILE
#
# versi go-nya samain sama go.mod
FROM golang:1.26 AS build
WORKDIR /src
COPY attestation/ attestation/
COPY smart-contract/go.mod smart-contract/go.sum smart-contract/
RUN cd smart-contract && go mod download
COPY smart-contract/ smart-contract/
RUN cd smart-contract && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/diploma-registry .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/diploma-registry /diploma-registry
USER nonroot
EXPOSE 9999
ENV CHAINCODE_SERVER_ADDRESS=0.0.0.0:9999
ENTRYPOINT ["/diploma-registry"]
