# infra

Development infrastructure for the application layer: PostgreSQL, Keycloak, and the service definitions for oracle, siakad-mock, backend and frontend. The Fabric network is a separate compose project in `network/`. Everything here is **dev only**; every password and key is a throwaway value.

```text
infra/
  docker-compose.app.yml     project "ijazah-app"
  .env.example               copy to infra/.env (git-ignored)
  keycloak/realm-ijazah.json realm export imported on first start
  keycloak/make-e2e-realm.sh test-only variant (password grant on, MFA off)
  keycloak/realm-ijazah.demo.json + make-demo-realm.sh   demo-stack variant (MFA off, relaxed lockout, demo-seed client)
  docker-compose.demo.yml    the one-command demo stack (project "ijazah-demo")
  postgres/init-keycloak-db.sh creates the separate `keycloak` role/database on first volume init
```

## Start

```sh
cp infra/.env.example infra/.env                       # dev values; edit if you like
C="docker compose -f infra/docker-compose.app.yml --env-file infra/.env"

$C up -d                         # core: postgres, one-shot migrate, keycloak (no app Dockerfiles needed)
$C --profile seed run --rm db-seed   # optional synthetic graduates (backend/migrations/seed/dev_seed.sql)
$C --profile app up -d --build   # + siakad-mock, oracle, backend, frontend (needs their Dockerfiles)
$C down                          # stop, keep data
$C down -v                       # stop and delete postgres volume (re-imports the Keycloak realm next time)
```

Keycloak takes 1 to 3 minutes on first start (database schema + realm import). Wait for `healthy` in `$C ps`.

The realm is only imported when it does not exist yet (`--import-realm` ignores existing realms). After editing `realm-ijazah.json`, run `$C down -v` (or delete the realm in the admin console).

## URLs and ports (all bound to 127.0.0.1)

| What | URL |
|---|---|
| Keycloak (OIDC issuer) | `http://localhost:8180/realms/ijazah` |
| Keycloak admin console | `http://localhost:8180/admin` (master realm, `KEYCLOAK_ADMIN` / `KEYCLOAK_ADMIN_PASSWORD` from `.env`) |
| Backend API | `http://localhost:8080/api/v1` |
| Oracle | `http://localhost:8090` |
| SIAKAD mock | `http://localhost:8091` |
| Frontend | `http://localhost:5173` |
| PostgreSQL | `localhost:5432`, db `ijazah` (app) and `keycloak` (IdP) |

`DATABASE_URL` for a backend run on the host: `postgres://ijazah:ijazah-dev-password@localhost:5432/ijazah?sslmode=disable`.

## Dev users (realm `ijazah`)

DEV ONLY passwords, defined in `keycloak/realm-ijazah.json`. Roles are realm roles in `realm_access.roles`; `msp` and `nim` are custom claims from user attributes; access tokens carry `aud` = `backend`.

| Username | Password | Realm role | Claim |
|---|---|---|---|
| `regulator1` | `DevOnly-regulator1-2026` | `regulator-admin` | `msp=RegulatorMSP` |
| `itb-registrar1` | `DevOnly-itb-registrar1-2026` | `institution-registrar` | `msp=ITBMSP` |
| `itb-admin1` | `DevOnly-itb-admin1-2026` | `institution-admin` | `msp=ITBMSP` |
| `univb-registrar1` | `DevOnly-univb-registrar1-2026` | `institution-registrar` | `msp=UnivBMSP` |
| `univb-admin1` | `DevOnly-univb-admin1-2026` | `institution-admin` | `msp=UnivBMSP` |
| `student-2001` | `DevOnly-student-2001-2026` | `student` | `nim=13521001` |
| `student-2002` | `DevOnly-student-2002-2026` | `student` | `nim=13521002` |

Admin accounts (`regulator1`, `itb-admin1`, `univb-admin1`) have the `CONFIGURE_TOTP` required action: the first interactive login forces TOTP enrolment (use any authenticator app). Verifiers are anonymous and need no account.

Realm settings worth knowing: brute-force protection on (5 failures, temporary lockout, up to 15 min); access token 5 min, SSO idle 30 min, SSO max 8 h; refresh token rotation on; password policy `length(12) and notUsername`; self-registration off; `msp` and `nim` are managed user-profile attributes editable by admins only (a user cannot change their own institution or NIM). Clients: `frontend` (public, authorization code + PKCE S256 enforced, redirect `http://localhost:5173/*`, direct grants off), `backend` (bearer-only resource server; the frontend's access tokens get `aud: backend` through an audience mapper).

### Automated tests (password grant)

The real realm has direct grants off and MFA on for admins, so headless logins fail by design. For e2e/benchmark runs generate a test realm and start Keycloak with it, never in a shared environment:

```sh
sh infra/keycloak/make-e2e-realm.sh          # writes infra/keycloak/realm-ijazah.e2e.json (git-ignored)
KEYCLOAK_REALM_FILE=./keycloak/realm-ijazah.e2e.json $C up -d
curl -s -d grant_type=password -d client_id=frontend -d username=itb-registrar1 \
     -d password=DevOnly-itb-registrar1-2026 http://localhost:8180/realms/ijazah/protocol/openid-connect/token
```

## Database

`migrate` runs `backend/migrations` (golang-migrate) on every `up`; it is idempotent. The schema, conventions and hash-chain definition are in `backend/migrations/README.md`. Roll back one step: `docker run --rm --network ijazah-app_default -v "$PWD/backend/migrations:/migrations:ro" migrate/migrate:v4.18.1 -path=/migrations -database "postgres://ijazah:<password>@postgres:5432/ijazah?sslmode=disable" down 1`. Schema assertions: see `backend/migrations/tests/schema_assertions.sql`.

## Mapping to the Fabric network (macOS and Linux)

The Fabric network (`make network-up`) runs as its own compose project and publishes the peer ports on the host (ITB 7051, Regulator 8051, UnivB 9051; see `contracts/identities.md`). The backend container reaches Fabric through the host:

- `extra_hosts` in the compose file maps `peer0.itb.local`, `peer0.regulator.local`, `peer0.univb.local` and `host.docker.internal` to `host-gateway`. This works on Docker Desktop (macOS/Windows), Colima and Linux Docker.
- `FABRIC_PEER_ENDPOINT_<ORG>` defaults to `peer0.<org>.local:<port>`, so the TLS server name equals the certificate SAN and no server-name override is needed. Alternative: set the endpoint to `host.docker.internal:7051` and make the backend use the TLS server-name override `peer0.itb.local`.
- `network/organizations` is mounted read-only at `FABRIC_CRYPTO_DIR=/fabric/organizations`.
- Default `FABRIC_MOCK=1` runs the backend against the in-memory fake Fabric client, so the app stack works without the network. Set `FABRIC_MOCK=0` in `infra/.env` once `make network-up && make cc-deploy` succeeded.
- Not chosen: `network_mode: host` does not work on macOS (the VM's host network is not the Mac's), and joining the network's docker network would couple the two compose projects.

The Fabric Gateway client only talks to the gateway peer of the identity's org; the peer reaches the other orgs' peers and orderers itself inside the Fabric network.

## Notes for service authors

- Build contexts: `oracle` and `backend` build with context = repo root and `dockerfile: <service>/Dockerfile` (they use `replace => ../attestation`); `siakad-mock` and `frontend` build with their own directory as context. Frontend build args: `VITE_OIDC_AUTHORITY`, `VITE_OIDC_CLIENT_ID`, `VITE_API_URL`; nginx on port 80 is mapped to 5173.
- Healthchecks: postgres (`pg_isready`), keycloak (management port 9000), frontend (`wget` to `/healthz`). `oracle`, `siakad-mock` and `backend` images are distroless (no shell, no wget), so their binaries have a `-healthcheck` flag (one GET to the local `/healthz`, exit 0 or 1) and the compose healthchecks run `/oracle -healthcheck`, `/siakad-mock -healthcheck`, `/usr/local/bin/backend -healthcheck`. `depends_on: condition: service_healthy` therefore works for them.
- The oracle's `/data` is owned by `nonroot` inside the image (`COPY --chown`), so a fresh named volume is writable and the compose file no longer runs the oracle as root.
- A separate, self-contained stack for demos and testers is `docker-compose.demo.yml` (`make demo`, see `../DEMO.md`): demo realm, simulated ledger, tmpfs PostgreSQL, seeded sample data. It is a different compose project (`ijazah-demo`) and does not use `infra/.env`.
- The backend validates tokens against `OIDC_ISSUER=http://localhost:8180/realms/ijazah` (what Keycloak puts in `iss`) but cannot reach `localhost:8180` from its container, so it gets `OIDC_JWKS_URL=http://keycloak:8180/realms/ijazah/protocol/openid-connect/certs`. Keycloak listens on 8180 inside the container as well, and `KC_HOSTNAME_BACKCHANNEL_DYNAMIC=true` lets in-network requests work.
- Env names follow `backend/.env.example` and the oracle/siakad-mock config packages (`ORACLE_HOLDER_KEY`, `ORACLE_CLAIMS_KEY`, `ORACLE_ED25519_SEED`, `SIAKAD_URL`, `AUDIT_SALT`, ...). If those change, edit the matching `environment:` block.

## Makefile targets to add (root Makefile is not edited by this workstream)

```make
INFRA_COMPOSE := docker compose -f infra/docker-compose.app.yml --env-file infra/.env

app-up:            ## core + app services
	@test -f infra/.env || cp infra/.env.example infra/.env
	$(INFRA_COMPOSE) --profile app up -d --build

app-core-up:       ## postgres, migrations, keycloak only
	@test -f infra/.env || cp infra/.env.example infra/.env
	$(INFRA_COMPOSE) up -d

app-down:
	$(INFRA_COMPOSE) --profile app --profile seed down

app-reset:         ## also deletes postgres data and re-imports the Keycloak realm
	$(INFRA_COMPOSE) --profile app --profile seed down -v

db-migrate:
	$(INFRA_COMPOSE) run --rm migrate

db-seed:
	$(INFRA_COMPOSE) --profile seed run --rm db-seed
```

Add to `.gitignore`: `infra/.env` and `infra/keycloak/realm-ijazah.e2e.json`.
