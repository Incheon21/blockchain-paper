.PHONY: doctor fmt check

doctor:
	@sh scripts/doctor.sh

fmt:
	cd chaincode && go fmt ./...

check:
	@cd chaincode && files="$$(gofmt -l .)"; if [ -n "$$files" ]; then printf 'Run make fmt; unformatted files:\n%s\n' "$$files"; exit 1; fi
	cd chaincode && go test ./...
	cd chaincode && go vet ./...
