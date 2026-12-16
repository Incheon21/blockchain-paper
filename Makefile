.PHONY: doctor fmt check network-up network-down cc-deploy smoke app-up app-core-up app-down app-reset db-migrate db-seed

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
