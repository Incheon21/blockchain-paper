# Build context: siakad-mock/   (docker build -t siakad-mock siakad-mock)
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod ./
COPY mockserver ./mockserver
COPY cmd ./cmd
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/siakad-mock ./cmd/siakad-mock

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/siakad-mock /siakad-mock
COPY data /data
ENV SIAKAD_ADDR=:8091 SIAKAD_SEED_FILE=/data/students.json
EXPOSE 8091
USER nonroot
ENTRYPOINT ["/siakad-mock"]
