# Build context: the repository root (the backend imports ../attestation via a go.mod replace).
#   docker build -f backend/Dockerfile -t diploma-backend .
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY attestation/ attestation/
COPY backend/go.mod backend/go.sum backend/
WORKDIR /src/backend
RUN go mod download
COPY backend/ .
RUN CGO_ENABLED=0 go build -p 2 -trimpath -ldflags="-s -w" -o /out/backend ./cmd/server

FROM alpine:3.21
RUN apk add --no-cache ca-certificates && adduser -D -u 10001 app
USER app
COPY --from=build /out/backend /usr/local/bin/backend
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/backend"]
