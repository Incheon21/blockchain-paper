# Build context = repository root, so ../attestation (and, for tests, ../siakad-mock) resolve:
#   docker build -f oracle/Dockerfile -t diploma-oracle .
FROM golang:1.26 AS build
WORKDIR /src
COPY attestation ./attestation
COPY siakad-mock/go.mod ./siakad-mock/go.mod
COPY siakad-mock/mockserver ./siakad-mock/mockserver
COPY oracle ./oracle
WORKDIR /src/oracle
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/oracle ./cmd/oracle

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/oracle /oracle
# Signing key and diploma store live here; mount a volume. Never bake keys into the image.
ENV ORACLE_ADDR=:8090 ORACLE_DATA_DIR=/data
VOLUME /data
EXPOSE 8090
USER nonroot
ENTRYPOINT ["/oracle"]
