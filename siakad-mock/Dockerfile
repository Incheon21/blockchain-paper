# context-nya siakad-mock/   (docker build -t siakad-mock siakad-mock)
# biar langsung gagal kalo versi go di image kurang, bukan malah download toolchain baru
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
# SIAKAD_DEMO_PANEL sengaja ga diisi di sini, cuma dinyalain compose demo
ENV SIAKAD_ADDR=:8091 SIAKAD_SEED_FILE=/data/students.json
EXPOSE 8091
USER 65532:65532
HEALTHCHECK --interval=10s --timeout=4s --start-period=3s --retries=6 CMD ["/siakad-mock", "-healthcheck"]
ENTRYPOINT ["/siakad-mock"]
