.PHONY: test

# Packages share the test database, so run them one at a time.
test:
	go test ./... -p 1

.PHONY: dev
# Runs the API with the local config; scripts/setup.sh creates it.
dev:
	go run ./cmd/eddy-api -config .eddy_config.json
