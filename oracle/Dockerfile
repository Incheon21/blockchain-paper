# context-nya root repo soalnya go.mod pake replace ke ../attestation sama ../siakad-mock (buat tes)
#   docker build -f oracle/Dockerfile -t diploma-oracle .
# biar langsung gagal kalo versi go di image kurang, bukan malah download toolchain baru
FROM golang:1.26-alpine AS build
ENV GOTOOLCHAIN=local CGO_ENABLED=0 GOFLAGS=-mod=readonly
WORKDIR /src
COPY attestation ./attestation
COPY siakad-mock/go.mod ./siakad-mock/go.mod
COPY oracle/go.mod oracle/go.sum ./oracle/
WORKDIR /src/oracle
RUN go mod download
COPY oracle ./
RUN go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/oracle ./cmd/oracle \
 && mkdir /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/oracle /oracle
# /data isinya kunci sama store. udah punya nonroot (65532) jadi volume baru bisa langsung ditulis
COPY --from=build --chown=65532:65532 /out/data /data
ENV ORACLE_ADDR=:8090 ORACLE_DATA_DIR=/data
VOLUME /data
EXPOSE 8090
USER 65532:65532
HEALTHCHECK --interval=10s --timeout=4s --start-period=5s --retries=6 CMD ["/oracle", "-healthcheck"]
ENTRYPOINT ["/oracle"]
