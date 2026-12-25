# Eddystone (API): notes for coding agents

Eddystone is a self-hosted reflection journal: a Go API (this repo) and a React UI (`../eddystone-ui`, https://github.com/calebglawson/eddystone-ui). It is not a medical product; keep user-facing wording to "reflection", never claims to diagnose or treat (see DISCLAIMER.md).

## Set it up

Prerequisites: Docker with compose v2, Go 1.27+, Node 20+, git, curl, and an Anthropic API key.

1. `scripts/setup.sh`. It writes `.eddystone_config.json` (random `api_token`), writes `.env`, starts Postgres on 127.0.0.1:5434, clones eddystone-ui next to this repo, writes `../eddystone-ui/.env.local` with the same token, and runs `npm ci`. It's idempotent.
2. Put the key in `.eddystone_config.json` as `anthropic_api_key`, or export `ANTHROPIC_API_KEY`. Ask the user for it; never invent or commit one.
3. `make dev` (API on 127.0.0.1:8090), and in `../eddystone-ui`: `npm run dev` (http://localhost:5173).
4. Check: `curl -s -H "Authorization: Bearer $(node -p 'require("./.eddystone_config.json").api_token')" localhost:8090/api/app` returns JSON. The UI's first screen is the "Before you start" notice.

Only `anthropic_api_key` is needed beyond what setup writes. Optional: voice and search by meaning (below), `poppler-utils` for book uploads (`pdftotext`, `pdfinfo`), tesseract + language data for scanned books (`ocr_language`, default `eng`), ntfy reminders (`ntfy_*`), `crisis_resources` for non-US users.

## Voice (optional)

- Local: `scripts/setup.sh --voice`. It uses CUDA images if `docker run --gpus all` works, CPU images otherwise, downloads models and six extra CC0 voices (`deploy/voice/kokoro-voices.txt`) to `data/voice/` (about 1.7 GB), starts `docker compose --profile voice`, sets `whisper_url`/`tts_url`, and smoke-tests both. Restart `make dev` afterwards.
- Server with systemd: `sudo deploy/voice/install.sh` (needs the NVIDIA Container Toolkit).
- The browser mic needs HTTPS or localhost.

## Search by meaning (optional)

`scripts/setup.sh --search` (or `sudo deploy/search/install.sh` on a server) runs a CPU embedding server and sets `embed_url`. Code: `internal/embed`, `internal/database/semantic.go`. Code that changes the text of a message, session note or document chunk in place must delete its `passage_embedding` row in the same transaction, after the update.

## Everything in containers

`docker compose --profile full up --build` after `scripts/setup.sh`, with `ANTHROPIC_API_KEY` exported. Serves https://localhost:8443 (local CA certificate).

## Working on the code

- Tests: `make test` with `EDDYSTONE_TEST_DATABASE_URL="postgresql://postgres:postgres@localhost:5434/eddystone_test?sslmode=disable"` (create the DB once: `docker exec eddystone-db psql -U postgres -c 'CREATE DATABASE eddystone_test'`). Packages share the DB, so tests run with `-p 1`.
- After changing a JSON type the API sends, run `make types` to regenerate the UI's types (`../eddystone-ui/src/api/generated`, config in `tygo.yaml`) and commit them in the UI repo; `make types-check` fails when they're stale (it also covers `internal/handlers/contract.go`, the digest the UI compares at startup). Names follow the glossary in CONTRIBUTING.md.
- Evals (`make eval`) call the real model and cost money. When a change touches what the model sees (prompts, tools, model settings), ask the user whether to run them, and run only the affected scenarios with `EVAL_RUN` (see README "Releasing"). Never run them unasked.
- Schema: add a goose migration in `migrations/`, run `go run ./cmd/eddystone-api -config .eddystone_config.json -migrate-only`, then regenerate `.gen/` with jet (command in README). Never edit `.gen/` by hand. Migrations don't rewrite or drop user data unless the maintainer has decided to (e.g. removing a feature); say so in the migration and the commit.
- Questionnaires live in `internal/instruments/defs/` and must carry `citation`, `source_url` and `license_note`. Add one only with terms that allow it; mark non-commercial terms with `"noncommercial": true`, and update THIRD_PARTY_NOTICES.md.
- The library ships empty: never commit skill files (`library/skills/` is gitignored). Users draft entries from books they own; tests build their own invented fixtures (library/README.md).
- Keep the safety behavior on: crisis prompt, PHQ-9 item 9 flag, consent before recording or transcript upload, the first-use notice, and the sign-in (`internal/handlers/auth.go`: cookie or `api_token` on every `/api` route but the public `/api/auth` ones).
- Never log message content or transcripts. Never commit `.eddystone_config.json`, `.env` or `data/`.
- Invent example data. Names, relationships, workplaces and other details in code, tests, prompts, docs and commit messages are made up; never copy them from the user's sessions, screenshots, database or anything else they share.
- Releases: both repos get the same `vX.Y.Z` tag and `UI_VERSION` names the UI tag; see README "Releasing". `scripts/update.sh` moves a checkout pair to a release.
