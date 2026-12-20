.PHONY: demo-native demo-native-stop demo-native-status demo-native-logs demo-native-reset demo-native-oracle-stop demo-native-oracle-start demo-native-ledger doctor fmt check check-docker check-native network-up network-down cc-deploy smoke app-up app-core-up app-down app-reset db-migrate db-seed demo demo-seed demo-down demo-reset demo-logs demo-status demo-config demo-oracle-stop demo-oracle-start

MODULES := smart-contract attestation oracle siakad-mock backend network/tools/attest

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

# cek Dockerfile tanpa docker: semua sumber COPY/ADD harus ada dan ga kebuang .dockerignore.
# realm demo dibandingin sama generatornya kalo ada jq
check-docker:
	@files="$$(gofmt -l scripts/dockercheck)"; \
	if [ -n "$$files" ]; then printf 'Run gofmt -w; unformatted: %s\n' "$$files"; exit 1; fi
	@echo "== dockerfiles"
	@go run scripts/dockercheck/main.go -dockerfile oracle/Dockerfile -context . || exit 1
	@go run scripts/dockercheck/main.go -dockerfile backend/Dockerfile -context . || exit 1
	@go run scripts/dockercheck/main.go -dockerfile smart-contract/Dockerfile -context . || exit 1
	@go run scripts/dockercheck/main.go -dockerfile siakad-mock/Dockerfile -context siakad-mock || exit 1
	@go run scripts/dockercheck/main.go -dockerfile frontend/Dockerfile -context frontend || exit 1
	@sh scripts/check-demo-realm.sh

# cuma cek syntax, ga ada yang dijalanin
check-native:
	@echo "== native demo scripts"
	@bash -n scripts/demo-native.sh && sh -n scripts/demo-native-ledger.sh
	@if command -v node >/dev/null 2>&1; then node --check scripts/demo-native-ledger.mjs; fi

# jaringan fabric (butuh docker, ga ikut make check)
network-up:
	@bash network/network.sh up

network-down:
	@bash network/network.sh down

cc-deploy:
	@bash network/network.sh deploy-cc

smoke:
	@bash scripts/smoke.sh

# stack aplikasi (butuh docker, ga ikut make check)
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

# demo pake docker, project compose-nya sendiri (ijazah-demo) dan ledgernya simulasi.
# browser harus di mesin yang sama kaya docker soalnya url-nya localhost
DEMO_DC := DEMO_UID=$$(id -u) DEMO_GID=$$(id -g) COMPOSE_PARALLEL_LIMIT=2 docker compose -f infra/docker-compose.demo.yml

# build, nyalain semua, tunggu sehat, isi data, terus print url sama akun.
# ga pake `up --wait` soalnya migrate langsung exit dan tiap versi compose beda nanganinnya
demo:
	@sh scripts/demo-preflight.sh
	@mkdir -p demo/samples
	$(DEMO_DC) up -d --build
	$(DEMO_DC) --profile seed run --rm demo-seed
	@sh scripts/demo-wait.sh frontend oracle siakad-mock backend keycloak postgres
	@cat demo/BANNER.txt

# isi data aja, aman diulang
demo-seed:
	@mkdir -p demo/samples
	$(DEMO_DC) --profile seed run --rm demo-seed

# matiin dan hapus container. postgres di tmpfs jadi datanya ikut ilang
demo-down:
	$(DEMO_DC) --profile seed down --remove-orphans

# reset total: container, volume, sama file contoh
demo-reset:
	$(DEMO_DC) --profile seed down -v --remove-orphans
	@mkdir -p demo/samples
	@find demo/samples -mindepth 1 -maxdepth 1 ! -name .gitkeep -delete
	@echo "demo reset: containers, volumes and demo/samples cleared"

# satu service aja: make demo-logs SERVICE=backend
demo-logs:
	$(DEMO_DC) --profile seed logs -f --tail=100 $(SERVICE)

demo-status:
	$(DEMO_DC) --profile seed ps -a

# validasi file compose, ga nyalain apa apa
demo-config:
	$(DEMO_DC) --profile seed config -q && echo "demo compose file is valid"

# buat demo INCONCLUSIVE: oracle mati jadi status akademik ga bisa dipastiin
demo-oracle-stop:
	$(DEMO_DC) stop oracle

demo-oracle-start:
	$(DEMO_DC) start oracle
	@sh scripts/demo-wait.sh oracle

# demo tanpa docker, cuma butuh go sama node. ledgernya simulasi, login tanpa password.
# state, log, sama binary ada di .demo-native/
demo-native:
	@bash scripts/demo-native.sh start

demo-native-stop:
	@bash scripts/demo-native.sh stop

demo-native-status:
	@bash scripts/demo-native.sh status

# satu service aja: make demo-native-logs SERVICE=backend
demo-native-logs:
	@bash scripts/demo-native.sh logs $(SERVICE)

# stop, hapus .demo-native/ sama demo/samples, mulai dari nol (node_modules aman)
demo-native-reset:
	@bash scripts/demo-native.sh reset

# buat demo INCONCLUSIVE
demo-native-oracle-stop:
	@bash scripts/demo-native.sh oracle-stop

demo-native-oracle-start:
	@bash scripts/demo-native.sh oracle-start

# riwayat ledger simulasi sama cek rantai audit, ID itu nomor ijazah (opsional)
demo-native-ledger:
	@sh scripts/demo-native-ledger.sh $(ID)

-include native-fabric/native.mk
