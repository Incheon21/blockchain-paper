# Build context = repository root, because oracle/go.mod has `replace ... => ../attestation`
# (and ../siakad-mock, used only by the tests): both must sit next to oracle/ inside the image build.
#   docker build -f oracle/Dockerfile -t diploma-oracle .
# GOTOOLCHAIN=local: the image's Go must satisfy the go directive of go.mod (go 1.26.0); if it
# does not, fail loudly instead of downloading another toolchain during the build.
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
# The signing key and the diploma store live in /data. The image ships it owned by nonroot
# (uid 65532) so a fresh named volume mounted there is writable without running as root.
COPY --from=build --chown=65532:65532 /out/data /data
ENV ORACLE_ADDR=:8090 ORACLE_DATA_DIR=/data
VOLUME /data
EXPOSE 8090
USER 65532:65532
HEALTHCHECK --interval=10s --timeout=4s --start-period=5s --retries=6 CMD ["/oracle", "-healthcheck"]
ENTRYPOINT ["/oracle"]
