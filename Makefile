.PHONY: test

# Packages share the test database, so run them one at a time.
test:
	go test ./... -p 1

.PHONY: dev
# Runs the API with the local config; scripts/setup.sh creates it.
dev:
	go run ./cmd/eddystone-api -config .eddystone_config.json

.PHONY: types types-check
TYGO := go run github.com/gzuidhof/tygo@v0.2.21
# Writes the UI's API types (../eddystone-ui/src/api/generated) from the Go types; see tygo.yaml.
types:
	$(TYGO) generate

# Fails when the generated UI types are out of date with the Go types.
types-check: types
	@out="$$(git -C ../eddystone-ui status --porcelain -- src/api/generated)"; \
		if [ -n "$$out" ]; then echo "$$out"; echo "UI types are stale: commit them in eddystone-ui"; exit 1; fi
