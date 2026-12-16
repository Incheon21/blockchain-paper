.PHONY: demo-native demo-native-stop demo-native-status demo-native-logs demo-native-reset demo-native-oracle-stop demo-native-oracle-start demo-native-ledger doctor fmt check check-docker check-native network-up network-down cc-deploy smoke app-up app-core-up app-down app-reset db-migrate db-seed demo demo-seed demo-down demo-reset demo-logs demo-status demo-config demo-oracle-stop demo-oracle-start

MODULES := chaincode attestation oracle siakad-mock backend network/tools/attest

doctor:
	@sh scripts/doctor.sh

fmt:
	@for m in $(MODULES); do (cd $$m && go fmt ./...) || exit 1; done

check:
	@for m in $(MODULES); do \
		files="$$(cd $$m && gofmt -l .)"; \
		if [ -n "$$files" ]; then printf 'Run make fmt; unformatted files in %s:\n%s\n' "$$m" "$$files"; exit 1; fi; \
		echo "== $$m"; \
		(cd $$m && go test ./... && go vet ./...) || exit 1; \
	done
	@$(MAKE) --no-print-directory check-docker
	@$(MAKE) --no-print-directory check-native

# Static Dockerfile checks, no Docker needed: COPY/ADD sources exist in the build context and
# survive .dockerignore (scripts/dockercheck). The demo realm is compared with its generator when jq exists.
check-docker:
	@files="$$(gofmt -l scripts/dockercheck)"; \
	if [ -n "$$files" ]; then printf 'Run gofmt -w; unformatted: %s\n' "$$files"; exit 1; fi
	@echo "== dockerfiles"
	@go run scripts/dockercheck/main.go -dockerfile oracle/Dockerfile -context . || exit 1
	@go run scripts/dockercheck/main.go -dockerfile backend/Dockerfile -context . || exit 1
	@go run scripts/dockercheck/main.go -dockerfile chaincode/Dockerfile -context . || exit 1
	@go run scripts/dockercheck/main.go -dockerfile siakad-mock/Dockerfile -context siakad-mock || exit 1
	@go run scripts/dockercheck/main.go -dockerfile frontend/Dockerfile -context frontend || exit 1
	@sh scripts/check-demo-realm.sh

# Native demo scripts: syntax only, nothing is started and nothing needs Docker (node is optional here).
check-native:
	@echo "== native demo scripts"
	@bash -n scripts/demo-native.sh && sh -n scripts/demo-native-ledger.sh
	@if command -v node >/dev/null 2>&1; then node --check scripts/demo-native-ledger.mjs; fi

# Fabric network (needs Docker; not run by `make check`)
network-up:
	@bash network/network.sh up

network-down:
	@bash network/network.sh down

cc-deploy:
	@bash network/network.sh deploy-cc

smoke:
	@bash scripts/smoke.sh

# Application stack (needs Docker; not run by `make check`)
INFRA_COMPOSE := docker compose -f infra/docker-compose.app.yml --env-file infra/.env

app-up:
	@test -f infra/.env || cp infra/.env.example infra/.env
	$(INFRA_COMPOSE) --profile app up -d --build

app-core-up:
	@test -f infra/.env || cp infra/.env.example infra/.env
	$(INFRA_COMPOSE) up -d

app-down:
	$(INFRA_COMPOSE) --profile app --profile seed down

app-reset:
	$(INFRA_COMPOSE) --profile app --profile seed down -v

db-migrate:
	$(INFRA_COMPOSE) run --rm migrate

db-seed:
	$(INFRA_COMPOSE) --profile seed run --rm db-seed

# ---- Demo package (needs Docker; not run by `make check`). See DEMO.md. ----
# Separate compose project "ijazah-demo": own volumes, own tmpfs PostgreSQL, FABRIC_MOCK=1 (simulated ledger).
# The browser must run on the same machine as Docker (URLs are http://localhost:...).
DEMO_DC := DEMO_UID=$$(id -u) DEMO_GID=$$(id -g) COMPOSE_PARALLEL_LIMIT=2 docker compose -f infra/docker-compose.demo.yml

# build + start everything, wait until healthy, seed, print URLs and accounts.
# Why not `up --wait`: migrate is a one-shot service that exits 0 and `--wait` handling of exited
# one-shots differs between Compose versions. Instead the seed's depends_on waits for healthy
# backend/keycloak/siakad, and scripts/demo-wait.sh then waits for the rest.
demo:
	@sh scripts/demo-preflight.sh
	@mkdir -p demo/samples
	$(DEMO_DC) up -d --build
	$(DEMO_DC) --profile seed run --rm demo-seed
	@sh scripts/demo-wait.sh frontend oracle siakad-mock backend keycloak postgres
	@cat demo/BANNER.txt

# re-run the seed only (idempotent: it reports "already seeded" or a stale state, and changes nothing)
demo-seed:
	@mkdir -p demo/samples
	$(DEMO_DC) --profile seed run --rm demo-seed

# stop and remove containers. PostgreSQL is on tmpfs, so its data and the in-memory ledger are gone.
demo-down:
	$(DEMO_DC) --profile seed down --remove-orphans

# full reset: containers, volumes (oracle key and store) and the generated sample files
demo-reset:
	$(DEMO_DC) --profile seed down -v --remove-orphans
	@mkdir -p demo/samples
	@find demo/samples -mindepth 1 -maxdepth 1 ! -name .gitkeep -delete
	@echo "demo reset: containers, volumes and demo/samples cleared"

# follow logs; limit to one service with: make demo-logs SERVICE=backend
demo-logs:
	$(DEMO_DC) --profile seed logs -f --tail=100 $(SERVICE)

demo-status:
	$(DEMO_DC) --profile seed ps -a

# validate the compose file without starting anything
demo-config:
	$(DEMO_DC) --profile seed config -q && echo "demo compose file is valid"

# INCONCLUSIVE demo: with the oracle stopped a verification cannot be confirmed academically
demo-oracle-stop:
	$(DEMO_DC) stop oracle

demo-oracle-start:
	$(DEMO_DC) start oracle
	@sh scripts/demo-wait.sh oracle

# ---- Native demo (NO Docker, NO Keycloak, NO PostgreSQL; needs only Go and Node; not run by `make check`). ----
# Real siakad-mock, oracle and backend (simulated in-memory ledger, DEV_AUTH login without passwords) and
# the Vite dev server as plain processes. State, logs and binaries live in .demo-native/ (git-ignored).
demo-native:
	@bash scripts/demo-native.sh start

demo-native-stop:
	@bash scripts/demo-native.sh stop

demo-native-status:
	@bash scripts/demo-native.sh status

# follow logs; limit to one service with: make demo-native-logs SERVICE=backend
demo-native-logs:
	@bash scripts/demo-native.sh logs $(SERVICE)

# stop, delete .demo-native/ and demo/samples, start from scratch (node_modules is kept)
demo-native-reset:
	@bash scripts/demo-native.sh reset

# INCONCLUSIVE demo: with the oracle stopped a verification cannot be confirmed academically
demo-native-oracle-stop:
	@bash scripts/demo-native.sh oracle-stop

demo-native-oracle-start:
	@bash scripts/demo-native.sh oracle-start

# simulated ledger history, audit anchors and chain check; ID is the diploma reference number (optional)
demo-native-ledger:
	@sh scripts/demo-native-ledger.sh $(ID)

-include native-fabric/native.mk
