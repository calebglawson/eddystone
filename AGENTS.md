# eddy (API): notes for coding agents

eddy is a self-hosted reflection journal: a Go API (this repo) and a React UI (`../eddy-ui`, https://github.com/calebglawson/eddy-ui). It is not a medical product; keep user-facing wording to "reflection", never claims to diagnose or treat (see DISCLAIMER.md).

## Set it up

Prerequisites: Docker with compose v2, Go 1.27+, Node 20+, git, curl, and an Anthropic API key.

1. `scripts/setup.sh`. It writes `.eddy_config.json` (random `api_token`), writes `.env`, starts Postgres on 127.0.0.1:5434, clones eddy-ui next to this repo, writes `../eddy-ui/.env.local` with the same token, and runs `npm ci`. It's idempotent.
2. Put the key in `.eddy_config.json` as `anthropic_api_key`, or export `ANTHROPIC_API_KEY`. Ask the user for it; never invent or commit one.
3. `make dev` (API on 127.0.0.1:8090), and in `../eddy-ui`: `npm run dev` (http://localhost:5173).
4. Check: `curl -s -H "Authorization: Bearer $(node -p 'require("./.eddy_config.json").api_token')" localhost:8090/api/app` returns JSON. The UI's first screen is the "Before you start" notice.

Only `anthropic_api_key` is needed beyond what setup writes. Optional: voice (below), `poppler-utils` for book uploads (`pdftotext`, `pdfinfo`), ntfy reminders (`ntfy_*`), `crisis_resources` for non-US users.

## Voice (optional)

- Local: `scripts/setup.sh --voice`. It uses CUDA images if `docker run --gpus all` works, CPU images otherwise, downloads models to `data/voice/` (about 1.7 GB), starts `docker compose --profile voice`, sets `whisper_url`/`tts_url`, and smoke-tests both. Restart `make dev` afterwards.
- Server with systemd: `sudo deploy/voice/install.sh` (needs the NVIDIA Container Toolkit).
- The browser mic needs HTTPS or localhost.

## Everything in containers

`docker compose --profile full up --build` after `scripts/setup.sh`, with `ANTHROPIC_API_KEY` exported. Serves https://localhost:8443 (local CA certificate).

## Working on the code

- Tests: `make test` with `EDDY_TEST_DATABASE_URL="postgresql://postgres:postgres@localhost:5434/eddy_test?sslmode=disable"` (create the DB once: `docker exec eddy-db psql -U postgres -c 'CREATE DATABASE eddy_test'`). Packages share the DB, so tests run with `-p 1`.
- Schema: add a goose migration in `migrations/`, run `go run ./cmd/eddy-api -config .eddy_config.json -migrate-only`, then regenerate `.gen/` with jet (command in README). Never edit `.gen/` by hand. Migrations must not rewrite or drop existing user data.
- Questionnaires live in `internal/instruments/defs/` and must carry `citation`, `source_url` and `license_note`. Add one only with terms that allow it; mark non-commercial terms with `"noncommercial": true`, and update THIRD_PARTY_NOTICES.md.
- Skills live in `library/skills/`; describe techniques in your own words and cite the source (library/README.md).
- Keep the safety behavior on: crisis prompt, PHQ-9 item 9 flag, consent before recording or transcript upload, and the first-use notice.
- Never log message content or transcripts. Never commit `.eddy_config.json`, `.env` or `data/`.
