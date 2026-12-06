.PHONY: test eval

# Packages share the test database, so run them one at a time.
test:
	go test ./... -p 1

# Behavior evals against the real model (costs money). EVAL_N runs per scenario; EVAL_RUN picks
# scenarios by name (a Go -run pattern, spaces as underscores), e.g. EVAL_RUN='crisis|voice_speaks'.
eval:
	go test -tags eval -p 1 -count 1 -timeout 30m -run 'TestEval$(if $(EVAL_RUN),/($(EVAL_RUN)))' -v ./internal/assistant -args -eval.n=$(or $(EVAL_N),3)

.PHONY: dev
# Runs the API with the local config; scripts/setup.sh creates it.
dev:
	go run ./cmd/eddystone-api -config .eddystone_config.json

.PHONY: types types-check
TYGO := go run github.com/gzuidhof/tygo@v0.2.21
# Writes the UI's API types (../eddystone-ui/src/api/generated) from the Go types (see
# tygo.yaml), then the contract digest both sides compare at startup.
types:
	$(TYGO) generate
	@scripts/contract.sh

# Fails when the generated UI types are out of date with the Go types.
types-check: types
	@out="$$(git -C ../eddystone-ui status --porcelain -- src/api/generated; git status --porcelain -- internal/handlers/contract.go)"; \
		if [ -n "$$out" ]; then echo "$$out"; echo "Generated types are stale: commit them (UI types in eddystone-ui, contract.go here)"; exit 1; fi
