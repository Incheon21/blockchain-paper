# Build context: siakad-mock/   (docker build -t siakad-mock siakad-mock)
# GOTOOLCHAIN=local: fail loudly instead of downloading a toolchain when the image's Go is older
# than the go directive of go.mod (go 1.26.0).
FROM golang:1.26-alpine AS build
ENV GOTOOLCHAIN=local CGO_ENABLED=0 GOFLAGS=-mod=readonly
WORKDIR /src
COPY go.mod ./
COPY mockserver ./mockserver
COPY cmd ./cmd
RUN go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/siakad-mock ./cmd/siakad-mock

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/siakad-mock /siakad-mock
COPY data /data
# SIAKAD_DEMO_PANEL (GET /demo) is deliberately NOT set here; only the demo compose file turns it on.
ENV SIAKAD_ADDR=:8091 SIAKAD_SEED_FILE=/data/students.json
EXPOSE 8091
USER 65532:65532
HEALTHCHECK --interval=10s --timeout=4s --start-period=3s --retries=6 CMD ["/siakad-mock", "-healthcheck"]
ENTRYPOINT ["/siakad-mock"]
