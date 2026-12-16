# Native (no Docker) Fabric network targets. Included by the root Makefile.
# Usage: make native-fabric-up | native-fabric-deploy | native-fabric-smoke |
#        native-fabric-inspect ARGS="blocks 10" | native-fabric-status |
#        native-fabric-down | native-fabric-reset
.PHONY: native-fabric-setup native-fabric-up native-fabric-down native-fabric-deploy native-fabric-smoke \
        native-fabric-status native-fabric-inspect native-fabric-reset native-fabric-register-oracle-key

native-fabric-setup:
	@bash native-fabric/fabric.sh setup

native-fabric-up:
	@bash native-fabric/fabric.sh up

native-fabric-down:
	@bash native-fabric/fabric.sh down

native-fabric-deploy:
	@bash native-fabric/fabric.sh deploy

native-fabric-smoke:
	@bash native-fabric/smoke.sh $(SMOKE_ARGS)

native-fabric-status:
	@bash native-fabric/fabric.sh status

native-fabric-inspect:
	@bash native-fabric/inspect.sh $(ARGS)

native-fabric-reset:
	@bash native-fabric/fabric.sh reset

# ORACLE_URL defaults to http://localhost:8090; ISSUER defaults to ITBMSP
native-fabric-register-oracle-key:
	@bash native-fabric/register-oracle-key.sh $(or $(ISSUER),ITBMSP)

# Off-chain services (siakad-mock, oracle, token helper, Go backend with the REAL Fabric client)
.PHONY: native-app-up native-app-down
native-app-up:
	@bash native-fabric/app.sh up

native-app-down:
	@bash native-fabric/app.sh down

# One-command demo on the REAL ledger (no Docker): Fabric + app + frontend + sample data. See native-fabric/demo.sh.
.PHONY: demo-native-fabric demo-native-fabric-stop demo-native-fabric-reset demo-native-fabric-follow
demo-native-fabric:
	@bash native-fabric/demo.sh start

demo-native-fabric-stop:
	@bash native-fabric/demo.sh stop

demo-native-fabric-reset:
	@bash native-fabric/demo.sh reset

demo-native-fabric-follow:
	@bash native-fabric/demo.sh follow

# Issue many diplomas at once on the running real-ledger demo: make demo-native-fabric-issue ORG=itb COUNT=20 [NAME=Teknik]
.PHONY: demo-native-fabric-issue
demo-native-fabric-issue:
	@python3 native-fabric/issue-bulk.py --org $(or $(ORG),itb) --count $(or $(COUNT),10) $(if $(NAME),--name "$(NAME)")
