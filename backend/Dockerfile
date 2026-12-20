# context-nya root repo soalnya go.mod pake replace ke ../attestation
#   docker build -f backend/Dockerfile -t diploma-backend .
#   docker build -f backend/Dockerfile --target backend-demo ...   (plus demoseed)
# biar langsung gagal kalo versi go di image kurang, bukan malah download toolchain baru
FROM golang:1.26-alpine AS build
ENV GOTOOLCHAIN=local CGO_ENABLED=0 GOFLAGS=-mod=readonly
WORKDIR /src
COPY attestation/ attestation/
COPY backend/go.mod backend/go.sum backend/
WORKDIR /src/backend
RUN go mod download
COPY backend/ .
# -p 2 biar ga makan memori di vm docker yang kecil
RUN go build -p 2 -trimpath -buildvcs=false -ldflags="-s -w" -o /out/backend ./cmd/server \
 && go build -p 2 -trimpath -buildvcs=false -ldflags="-s -w" -o /out/demoseed ./cmd/demoseed

# image demo: backend plus demoseed, cuma dipake compose demo
FROM gcr.io/distroless/static-debian12:nonroot AS backend-demo
COPY --from=build /out/backend /usr/local/bin/backend
COPY --from=build /out/demoseed /usr/local/bin/demoseed
EXPOSE 8080
USER 65532:65532
HEALTHCHECK --interval=10s --timeout=5s --start-period=10s --retries=12 CMD ["/usr/local/bin/backend", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/backend"]

# stage default: distroless, nonroot, ga ada shell
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/backend /usr/local/bin/backend
EXPOSE 8080
USER 65532:65532
HEALTHCHECK --interval=10s --timeout=5s --start-period=10s --retries=12 CMD ["/usr/local/bin/backend", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/backend"]
