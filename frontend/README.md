# Frontend (WS5)

React + TypeScript + Vite web app for the diploma verification system. Talks only to the backend REST API
(`contracts/backend.openapi.yaml`) and to Keycloak (OIDC, authorization code + PKCE). It never talks to Fabric.

## Run

Requires Node 20.19+ (developed on Node 26) and npm.

```sh
npm install
npm run dev:mock   # no backend needed: mock API on :8081 + Vite on :5173, fake role-picker login
npm run dev        # real backend (VITE_API_URL, default http://localhost:8080/api/v1) + real Keycloak
npm run dev:native # Vite only, persona picker + REAL tokens from the backend's POST /dev/token (backend with DEV_AUTH=1, FABRIC_MOCK=1)
```

| Script | What it does |
|---|---|
| `npm run dev:mock` | Starts `mock/server.mjs` (port `MOCK_PORT`, default 8081) and Vite with `VITE_MOCK_AUTH=1` |
| `npm run mock:api` | Only the mock API |
| `npm run dev` | Vite against the real backend and Keycloak |
| `npm run dev:native` | Vite with `VITE_DEV_AUTH=1` (native demo, started by `make demo-native`). The login page shows a persona picker (the eight users of the Docker demo realm), gets a real signed token from `POST <backend>/dev/token` and every API call carries it. Dev banner is shown; no passwords, nothing about real sign-in is exercised |
| `npm run check:bundle` | builds twice and fails if a normal build (no `VITE_DEV_AUTH`) contains the dev-auth code (`/dev/token`, the dev session key); also checks the `VITE_DEV_AUTH=1` build does contain it |
| `npm run typecheck` / `lint` / `test` / `build` | tsc, eslint, vitest, production build into `dist/` |

Configuration (Vite env, see `.env.example`): `VITE_API_URL`, `VITE_OIDC_AUTHORITY`
(default `http://localhost:8180/realms/ijazah`), `VITE_OIDC_CLIENT_ID` (default `frontend`), `VITE_MOCK_AUTH`, `VITE_DEV_AUTH`.
Real mode needs the Keycloak client `frontend` (public, PKCE) with redirect URI `http://localhost:5173/*`
(see `contracts/identities.md`). The OIDC callback route is `/auth/callback`.

## Pages and routes

| Route | Who | What |
|---|---|---|
| `/v/:issuerMSP/:diplomaId` | anyone (QR target) | Pick the PDF, SHA-256 is computed in the browser (WebCrypto), only the digest is sent to `POST /verify`. Big plain-language verdict plus expandable "Detail pemeriksaan" |
| `/verify` | anyone | Same, with the issuer code and reference number typed in |
| `/s/:token` | anyone with the link | Share view: verdict, expiry, PDF link |
| `/institution` | `institution-registrar`, `institution-admin` | Issue (registrar), list with status, download PDF, revoke with reason code and confirmation, replace with corrected claims, erase holder data (admin). Each action is tracked as in progress / recorded / failed with the oracle and chaincode rejection reasons; a 502 stays "in progress" because the backend keeps the request in its outbox |
| `/student` | `student` | Own diplomas, create share link with expiry, copy, revoke |
| `/regulator` | `regulator-admin` | Issuers (register, enable/disable), oracle keys (register, revoke), audit trail with hash-chain verify and, when filtered by reference number, the diploma's on-chain history (tx id, time, status, version) from `GET /admin/audit?diplomaId=`. No personal data is shown |
| `/login`, `/auth/callback` | | OIDC sign-in |

Route guards (`src/auth/guards.tsx`) are a convenience only; the backend enforces authorization.
Language: Indonesian by default, EN toggle in the header (stored in localStorage). INCONCLUSIVE uses a different
colour, icon, dashed border and wording than INVALID, and says explicitly that it does not mean the diploma is fake.

## Mock mode

`npm run dev:mock` shows a dev banner and a role picker on `/login` (regulator1, itb-registrar1, itb-admin1,
univb-registrar1, student-2001, student-2002). The fake token is an unsigned JWT with `realm_access.roles`, `msp`, `nim`.
The mock keeps state in memory; `POST http://localhost:8081/mock/reset` restores the fixtures.

Sample PDFs whose SHA-256 matches the fixtures: `http://localhost:8081/mock` (links to `/mock/samples/<diplomaId>.pdf`).

| Reference (issuer `ITBMSP`) | Upload its own sample PDF | Verdict |
|---|---|---|
| `dpl-valid-0001`, `dpl-valid-0007` | matching | VALID |
| `dpl-valid-0001` | any other PDF | INVALID (document differs) |
| `dpl-nograd-0006` | matching | INVALID (academic NOT_GRADUATED) |
| `dpl-revoked-0002` | any | REVOKED |
| `dpl-old-0003` | any | SUPERSEDED (replacedBy `dpl-new-0004`) |
| `dpl-incon-0005` | matching | INCONCLUSIVE (evidence UNAVAILABLE) |
| anything else | any | NOT_FOUND |

Share tokens: `demo-share-valid`, `demo-share-revoked`, `demo-share-expired`, `demo-share-revokedid` (a revoked diploma).
Issuing/replacing in the institution dashboard: NIM `00000000` is rejected like an unknown student (422), a name containing
"mismatch" gives a claims mismatch (422), a program containing "belum" gives NOT_YET_GRADUATED (422), NIM `99999999`
gives 502 (ledger or oracle down). The mock also implements `GET /diplomas/{id}/pdf` (see gaps). Audit tamper demo:
`POST /mock/tamper`, then "Periksa rantai audit" reports the first bad entry.

## Layout

```
src/api/types.ts      all API types (hand-written from the OpenAPI file)
src/api/client.ts     fetch client, ApiError (status, code, reason)
src/auth/             oidc-client-ts provider, mock login, role helpers, RequireRole guard
src/i18n/             id.ts (primary) and en.ts dictionaries
src/lib/              hash (WebCrypto SHA-256), verdict mapping, share store, formatting
src/components/       banner, details table, modal, states, error boundary, layout
src/pages/            one file per page
mock/                 mock API and dev launcher
```

## Docker

```sh
docker build -t ijazah-frontend --build-arg VITE_API_URL=http://localhost:8080/api/v1 \
  --build-arg VITE_OIDC_AUTHORITY=http://localhost:8180/realms/ijazah .
docker run --rm -p 5173:80 ijazah-frontend
```

nginx serves the static build with an SPA fallback (so `/v/...`, `/s/...`, `/auth/callback` work) and `/healthz`.
URLs are baked in at build time. The Keycloak redirect URI must match where the image is served.

## API gaps noticed (OpenAPI file is frozen; handled client-side)

1. Response schemas are missing for `GET /diplomas`, `/me/diplomas` (assumed `DiplomaView[]`), `/admin/issuers`
   (`{mspId, enabled}[]`), `/admin/oracle-keys` (`{issuerMSP, keyId, publicKey?, revoked?}[]`) and `/admin/audit`
   (`{entries[], anchors[]}`). The client also accepts `{items: []}`. Types are marked ASSUMED in `src/api/types.ts`.
2. No endpoint to download an issued PDF for the institution. The UI calls a proposed `GET /diplomas/{id}/pdf`.
3. No endpoint to list a student's shares. The UI remembers tokens created in this browser (localStorage) only.
4. `DELETE /me/shares/{token}` in the OpenAPI file differs from `DELETE /share/{token}` in IMPLEMENTATION_PLAN.md; the client follows the OpenAPI file.
5. `POST /verify` requires a digest, so a paper-diploma "status only" check (plan D8) is not possible.
6. `ShareView` has no diploma metadata (certificate number, issuer MSP), so the share page cannot offer a link to the replacement diploma.
7. `revoke` and `replace` responses and the 4xx/5xx bodies are not specified; the client reads `{code, reason, message}` on errors.
   `VerifyResult.message` format ("Indonesian and English") is unspecified, so it is shown only in the details as a system note.
8. `ReplaceRequest.reasonCode` is a free string; the UI offers the same three codes as revoke.
