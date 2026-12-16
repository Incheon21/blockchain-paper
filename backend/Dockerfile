# Build context: the repository root (backend/go.mod has `replace ... => ../attestation`).
#   docker build -f backend/Dockerfile -t diploma-backend .            # production-like image
#   docker build -f backend/Dockerfile --target backend-demo ...        # demo image (adds demoseed)
# GOTOOLCHAIN=local: fail loudly instead of downloading a toolchain when the image's Go is older
# than the go directive of go.mod (go 1.26.0).
FROM golang:1.26-alpine AS build
ENV GOTOOLCHAIN=local CGO_ENABLED=0 GOFLAGS=-mod=readonly
WORKDIR /src
COPY attestation/ attestation/
COPY backend/go.mod backend/go.sum backend/
WORKDIR /src/backend
RUN go mod download
COPY backend/ .
# -p 2 keeps peak memory low on small Docker VMs.
RUN go build -p 2 -trimpath -buildvcs=false -ldflags="-s -w" -o /out/backend ./cmd/server \
 && go build -p 2 -trimpath -buildvcs=false -ldflags="-s -w" -o /out/demoseed ./cmd/demoseed

# Demo image: the backend plus the one-shot seeding tool. Only the demo compose file uses this target.
FROM gcr.io/distroless/static-debian12:nonroot AS backend-demo
COPY --from=build /out/backend /usr/local/bin/backend
COPY --from=build /out/demoseed /usr/local/bin/demoseed
EXPOSE 8080
USER 65532:65532
HEALTHCHECK --interval=10s --timeout=5s --start-period=10s --retries=12 CMD ["/usr/local/bin/backend", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/backend"]

# Default (last) stage: distroless, nonroot, no shell, no demo tooling.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/backend /usr/local/bin/backend
EXPOSE 8080
USER 65532:65532
HEALTHCHECK --interval=10s --timeout=5s --start-period=10s --retries=12 CMD ["/usr/local/bin/backend", "-healthcheck"]
ENTRYPOINT ["/usr/local/bin/backend"]
