# siakad-mock

A synthetic SIAKAD (academic information system) for the diploma-verification prototype. It implements the REST contract in `contracts/siakad.openapi.yaml` that an institution must expose, so the oracle can be developed and tested without a real student system. **All data is synthetic.**

Status: prototype test double. It is not a model of any real SIAKAD, and it has no persistence beyond the seed file.

## Run

```sh
cd siakad-mock
export SIAKAD_API_KEY=dev-siakad-key-change-me
go run ./cmd/siakad-mock            # listens on :8091
# or: docker build -t siakad-mock . && docker run --rm -p 8091:8091 -e SIAKAD_API_KEY=... siakad-mock
```

| Env var | Default | Meaning |
|---|---|---|
| `SIAKAD_API_KEY` | none (required) | expected `X-API-Key` header |
| `SIAKAD_ADDR` | `:8091` | listen address |
| `SIAKAD_SEED_FILE` | `data/students.json` | seed file (also reloaded by `POST /admin/reload`) |
| `SIAKAD_INSTITUTION` | empty | serve only `ITBMSP` or `UnivBMSP` students; empty serves all |

## Seed data (`data/students.json`)

| NIM | Institution | Scenario |
|---|---|---|
| `13520001` | ITBMSP | graduated (happy path) |
| `13520002` | ITBMSP | graduated |
| `13521003` | ITBMSP | active, not yet graduated (flip it during a demo) |
| `13519004` | ITBMSP | withdrawn |
| `13518005` | ITBMSP | graduated; SIAKAD name is `Rizky Pratama`, the "printed diploma" says `Rizki Pratama` (altered-name scenario) |
| `22010001` | UnivBMSP | graduated |
| `22010002` | UnivBMSP | active |
| anything else | | `404` (unknown student) |

The `institution` and `note` fields in the seed are not returned by the API. NIMs are unique across institutions, so one instance can serve both; use `SIAKAD_INSTITUTION` to run one instance per institution.

## API

All endpoints except `/healthz` need `X-API-Key`.

```sh
H='X-API-Key: dev-siakad-key-change-me'
curl localhost:8091/healthz
curl -H "$H" localhost:8091/students/13520001/graduation
# {"nim":"13520001","name":"Budi Santoso","program":"Teknik Informatika","status":"GRADUATED","graduationDate":"2024-07-20","certificateNumber":"ITB/2024/IJZ/000101"}
curl -H "$H" localhost:8091/students/99999999/graduation     # 404
```

Demo admin endpoints (same key):

```sh
# Late graduation: active student becomes a graduate
curl -X PUT -H "$H" -d '{"status":"GRADUATED","graduationDate":"2026-12-01","certificateNumber":"ITB/2026/IJZ/000900"}' \
  localhost:8091/admin/students/13521003/status
# Degree annulled / withdrawn after issuance: a later VERIFY through the oracle will now fail
curl -X PUT -H "$H" -d '{"status":"WITHDRAWN"}' localhost:8091/admin/students/13520001/status
# Restore the seed
curl -X POST -H "$H" localhost:8091/admin/reload
```

`GRADUATED` keeps the existing graduation date and certificate number unless you supply new ones; a student with neither gets `400`. Other statuses clear both fields. Changes live in memory only.

## Privacy

NIM and names are never logged: request logs carry only the route pattern (for example `GET /students/{nim}/graduation`), status code, and duration.

## Check

```sh
gofmt -l . && go vet ./... && go test ./...
```
