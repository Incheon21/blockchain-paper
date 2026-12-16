.PHONY: doctor fmt check

MODULES := chaincode attestation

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
