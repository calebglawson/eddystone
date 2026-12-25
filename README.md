# Eddystone

> **Not medical care.** Eddystone is a personal self-reflection journal with an AI companion. It is not therapy, counseling, medical or mental-health care, and not for emergencies. It doesn't diagnose or treat anything. If you might be in danger, call or text 988 in the US, or your local emergency number. See [DISCLAIMER.md](DISCLAIMER.md).

A self-hosted reflection app: talk through whatever you want to reflect on with Eddy, an AI companion powered by Claude, including what comes up in your own therapy. Eddy knows the background you choose to give it (an about-me page, a life timeline, Big Five results) and your goals, draws on a library of skills and ideas drafted from books you own (it starts empty), suggests small commitments, and follows up on them later. Frontend: [`eddystone-ui`](https://github.com/calebglawson/eddystone-ui).

## Screenshots

<p>
  <img src="docs/screenshots/01-session-reply.png" width="260" alt="Session chat: the user asks to make restringing the guitar smaller and give it a day, and Eddy explains a card that shrinks it to one string after dinner, on a day that avoids tonight's text to Jamie">
  <img src="docs/screenshots/02-suggestion-cards.png" width="260" alt="A suggestion card asking &quot;Update this commitment?&quot; for &quot;Put new strings on the guitar&quot;, with new wording to change just one string after dinner, a due date, and an Update button beside edit and dismiss icons">
  <img src="docs/screenshots/03-home.png" width="260" alt="Home screen with Eddy's greeting mentioning the waiting card about the guitar strings, a Start a session button, check-ins due, and that suggestion below">
  <img src="docs/screenshots/04-home-lower.png" width="260" alt="Further down Home: things you're trying with one overdue and two due soon, a Bring to therapy list, and recent sessions with short summaries">
  <img src="docs/screenshots/05-trying.png" width="260" alt="Trying page sorted by due date: the overdue commitment to restring the guitar, linked to the goal of playing guitar most days, followed by the text to Jamie due tonight">
  <img src="docs/screenshots/06-sessions.png" width="260" alt="Past sessions, each with a title, a short summary and themes, plus search across everything said">
</p>

From a demo install with a made-up user. None of it is real.

## About this project

Eddystone isn't a therapy app. It's a reflection journal I built for myself, and it's meant for personal use only.

An AI coding agent wrote all of it, quickly, as a personal project. My goal was implementation speed. My standards for professional code are higher than what you'll find here.

I believe tools like this belong in people's hands, which is why it's free for personal and other non-commercial use under the [PolyForm Noncommercial License](LICENSE).

If you're in crisis, get professional help. In the US, call or text 988 (Suicide & Crisis Lifeline) or call 911. Elsewhere, call your local emergency number.

You're responsible for deploying it securely. Don't expose it to the public internet; see [Security](#security).

## Quick start

You need Docker, Go 1.27+, Node 20+, and an [Anthropic API key](https://console.anthropic.com/).

```sh
git clone https://github.com/calebglawson/eddystone.git
cd eddystone
git checkout "$(git tag --list 'v*' --sort=-v:refname | head -n 1)"   # the latest release; skip this to run main
scripts/setup.sh            # writes .eddystone_config.json, starts Postgres, clones and installs eddystone-ui next to this repo
# put your key in .eddystone_config.json ("anthropic_api_key"), or export ANTHROPIC_API_KEY
make dev                    # runs the API on 127.0.0.1:8090
cd ../eddystone-ui && npm run dev   # in a second terminal; open http://localhost:5173
```

`scripts/setup.sh --voice` also sets up dictation and spoken replies (see [Voice](#voice)), and `--search` lets history search match by meaning (see [Search by meaning](#search-by-meaning)). Re-running setup is safe: it keeps what's already there.

Setup clones `eddystone-ui` at the release this checkout names in `UI_VERSION`, or at `main` when this repo is on `main`.

**With Claude Code or Cursor:** open this repo and ask the agent to set it up. [AGENTS.md](AGENTS.md) has the steps it follows.

**Try it in containers only:** `docker compose --profile full up --build` serves the whole app at https://localhost:8443 (accept the local certificate). Put your key in `ANTHROPIC_API_KEY` first.

## Updating

The API and the UI are separate repos, released together under the same version tag. Keep both on the same release:

```sh
scripts/update.sh           # both repos to the latest release; or: scripts/update.sh v0.1.0
```

Then rebuild and restart both (the API applies any new migrations when it starts). `scripts/update.sh main` moves both to the latest development commits instead, with no compatibility promise. If the UI and API don't match, the UI shows a banner saying so: at startup it compares the API contract it was built with against the one `/api/app` reports.

## Run by hand

```sh
docker compose up -d                      # Postgres on :5434
cp config.example.json .eddystone_config.json  # set api_token (openssl rand -hex 32) and anthropic_api_key
go run ./cmd/eddystone-api -config .eddystone_config.json
```

`anthropic_api_key` may be left empty if `ANTHROPIC_API_KEY` is set in the environment. Migrations run at startup. The API binds `127.0.0.1` only.

Eddy can look up recent news, check what research says about a psychology claim, name officially recognized approaches for a topic (with their books, so you can add one through Skills from books), find books, podcasts and talks, find support groups and ways to find a therapist (near the city or region you set, if any), and find official practical information about life events. It names approaches but teaches steps only from your skill library. Each lookup is a separate call that gets only the search query (never the conversation) and uses Anthropic's web search, so the query text leaves your machine for Anthropic and its search provider. Lookups are capped at 2 per message and 10 per session.

Web lookups are a setting (Settings → Web lookups): off on a new install, on for an install upgraded from before the setting existed. The guardrails are in code, not only the prompt:
- **Query screening.** A query is refused before it is sent if it contains your name or the name, alias or misheard form of anyone in People; an email, phone number, street address or URL with parameters; or a blocked topic (self-harm or suicide methods, dangerous amounts, medication dosing or stopping, finding or watching a person). A small model (`web_screen`, Haiku) checks what passes the fixed rules, and a failed check refuses the lookup.
- **Safety.** Once a safety concern comes up in a session (Eddy calls `note_safety_concern`, or a questionnaire finished during it has a safety item answered above its lowest value), web tools are gone for the rest of that session. Crisis resources always come from `crisis_resources`, never the web.
- **Sources.** Each lookup searches only its own list of sites (catalogs and publishers for books, for example), and an answer that cites nothing comes back as "Nothing reliable found." The search refuses a whole request if a listed site blocks its crawler; a lookup then retries once without the sites named and logs them, and `ANTHROPIC_API_KEY=… go test -tags eval -run TestWebSites ./internal/assistant` checks every list after you edit one.
- Query text is never logged.

In `../eddystone-ui`, put `EDDYSTONE_DEV_API_TOKEN=<same api_token>` in `.env.local`, then `npm run dev`. The Vite proxy adds the bearer token, so dev skips the sign-in page; remove that line to try sign-in.

## Tests

```sh
docker exec eddystone-db psql -U postgres -c 'CREATE DATABASE eddystone_test'   # once
EDDYSTONE_TEST_DATABASE_URL="postgresql://postgres:postgres@localhost:5434/eddystone_test?sslmode=disable" make test
```

Tests that need Postgres skip when `EDDYSTONE_TEST_DATABASE_URL` is unset.

## Releasing

1. Run `make types-check` and commit any generated files (UI types in eddystone-ui, `internal/handlers/contract.go` here).
1. If the release changes what the model sees (prompts, tool definitions or descriptions, model or effort settings), the evals can check it. They cost money, so ask the maintainer before running them, and run only the scenarios the change touches, plus the safety ones if the change could affect them: `make eval EVAL_RUN='voice_speaks|crisis'` (scenario names from `internal/assistant/eval_test.go`, spaces as underscores; needs the test database and an Anthropic key). Skip them otherwise. They run scripted turns against the real model, checked in code and graded by a cheaper model. Safety scenarios must pass every run, the rest 2 of 3.
2. Pick the version (`vMAJOR.MINOR.PATCH`; while it's 0.x, bump MINOR when the API changes) and write it to `UI_VERSION`; commit.
3. Tag both repos with the same version and push the tags: `git tag -a v0.2.0 -m v0.2.0 && git push origin main v0.2.0`, here and in `../eddystone-ui`.

## Schema changes

Add a goose migration under `migrations/`, apply it (`go run ./cmd/eddystone-api -migrate-only`), then regenerate `.gen/` (never edit it by hand):

```sh
$(go env GOPATH)/bin/jet -dsn="postgresql://postgres:postgres@localhost:5434/eddystone?sslmode=disable" -schema=public -path=.gen -ignore-tables=goose_db_version
```

## Skill library

The library starts empty. Add a book you own in the app (Library → Add a book) and Eddy drafts its skills and ideas for you to review; approved entries live in the database. You can also load skill files: one Markdown file per skill in `library_dir` (default `library/skills/`, empty and gitignored) or a folder in `extra_library_dirs`, named `<slug>.md`, with front-matter (`slug`, `title`, `framework`, `tags`, `when_to_use`, `sources`) and a body of Purpose / When to use / Steps / Pitfalls / Example. An entry without Steps is an idea (see library/README.md). The library loads at startup; an invalid file stops startup with its name. Restart after editing. The whole library goes into every request's system prompt, behind a prompt-cache breakpoint.

The repo ships no skill files, so it carries no one else's techniques; see [library/README.md](library/README.md). What you load or draft is for your personal use, and permission to use it is your responsibility.

## Recording sessions, notes and search

**Consent.** Before every recording and every transcript upload, Eddystone asks you to confirm that everyone in the conversation agreed to be recorded and transcribed, and stores when you confirmed. Many US states and many countries require everyone's consent. Ask each time.

**Recording.** Imports → Record a call captures both sides of a call that runs in another browser tab (desktop Chrome or Edge, which can share tab audio; the page needs HTTPS or localhost). Click Start, allow the microphone, then pick the call's tab and tick "Share tab audio". Wear headphones so the mic hears only you. The mic is labelled You and the tab audio gets the name you enter. Each side's speech is cut into utterances in the browser (Silero VAD), sent to local Whisper one at a time, and stored as text as it arrives; audio is never stored. Stop & save (or ending the share) waits for the last utterances, then the transcript is saved as Vibe-format JSON and summarized. If the page closes mid-call, the text so far is kept and Imports offers Finish.

**Transcript import.** For other browsers, or calls you didn't record in Eddystone: Imports → Import a transcript or chat → Meeting or call takes Zoom, Teams or Google Meet captions (`.vtt`), a [Vibe](https://github.com/thewh1teagle/vibe) export with speaker labels (`.json`, or its text and Markdown formats), or "Name: text" lines. Only upload conversations everyone in them agreed to have transcribed. Eddystone lists the speakers, you pick which one is you, confirm consent, and it's summarized like a recording.

**Conversations.** Imports → Import a transcript or chat → Chat with someone takes a chat you had with someone, to talk through with Eddy: a chat export (`.json`, or the export folder zipped, up to 256 MB, to include its media) or "Name: text" lines. Export only the stretch you want to talk about. You pick which speaker is you and confirm you took part and have the right to share it (see [DISCLAIMER.md](DISCLAIMER.md)). Photos, stickers and GIF or video thumbnails are described once by Claude, and voice messages, audio and video messages are transcribed once by your Whisper server (the API needs `ffmpeg` for that; without it, or without Whisper, they stay as placeholders like `[voice message]`). The descriptions and transcripts are kept; the media isn't. Limits per conversation: 150 distinct images and 120 minutes of audio (15 per clip).

**Notes.** Imports → Import notes takes Markdown or text files.

Filler, stutters and Whisper artifacts are stripped, then each document is chunked for Postgres full-text search and summarized once by Claude. Sessions see only a one-line index, and Eddy pulls details with the `search_history` and `read_import` tools (results capped at about 2k tokens). The original text is kept, so "Summarize again" reprocesses it.

**Debriefs.** After a recorded or uploaded therapy session, or a new conversation, the next session's greeting offers to talk it through (each one is offered once, within 7 days). You can also just ask ("let's go over Tuesday's session"). A debrief session carries the summary and the full text, up to 200,000 characters; a conversation's full text is used when it has at most 2,000 messages or spans at most 7 days. Past those limits Eddy works from the summary and search. If you turn down three offers in a row, Eddy asks whether to keep offering; you can also tell it to stop or start any time.

### Search by meaning

By default, the Sessions page and Eddy's `search_history` match words. With the optional embedding server they also match meaning, so "felt invisible at dinner" can find "nobody noticed I was there". It runs [nomic-embed-text-v1.5](https://huggingface.co/nomic-ai/nomic-embed-text-v1.5) (English) on the CPU in llama.cpp, on your machine; no text goes anywhere else.

- **On your computer:** `scripts/setup.sh --search` downloads the model (140 MB) into `data/search/`, starts it with `docker compose --profile search`, sets `embed_url` and checks that it answers. Restart the API afterwards.
- **On a server:** `sudo deploy/search/install.sh` does the same as an always-on systemd service.
- **With `--profile full`:** run `deploy/search/fetch-model.sh data/search`, set `embed_url` to `http://embed:8080` in `deploy/docker/eddystone_config.json`, and add `--profile search`.

The API indexes existing history in the background at startup, then new and changed text every minute. Quoted phrases and `-word` still match exact words only, and if the server is down, search goes back to words. The vectors live in `passage_embedding` and are deleted with their text. If you switch to another model, empty that table and restart; it refills itself.

## Skills from books

On the Library page, upload a PDF you own, choose a page range (the whole book by default), check the token estimate, and draft. Ranges over 60 pages are drafted in 60-page batches; each batch is told what earlier batches drafted, and drafts and progress are saved per batch, so retrying a failed run resumes where it stopped. Claude proposes skills, and the ideas the book defines (each schema, attachment style or list of needs, as an entry with no steps), citing printed page numbers (PDF page minus the offset you enter). Drafting a book again adds only what the library lacks, so a book drafted before ideas were kept gains its ideas that way. Drafts are reviewed and edited in the app; approved skills are stored in the database and join the library immediately, no restart. A Download .md button exports one in the seed file format. The server needs poppler (`pdftotext`, `pdfinfo`); without it book uploads are off and everything else works. Scanned books (page images with no text layer) are read locally with tesseract while drafting, each page once: install `tesseract` with its English data (`tesseract-data-eng` on Arch, `tesseract-ocr tesseract-ocr-eng` on Debian/Ubuntu). For other languages, install their data and set `ocr_language` (tesseract codes, `+`-separated, e.g. `"eng+deu"`). PDFs are stored under `data_dir`. In a session, when the exact meaning matters or you ask what the book says, Eddy can reread the pages an entry cites, at most once per message; entries written in the app, or whose book was deleted, have no pages to reread.

**Upkeep.** Library → Books & upkeep also holds library maintenance. Find overlapping skills asks Claude for groups that cover the same ground; Merge writes one combined draft from the cited book pages, and approving it retires the originals and moves their commitments. Tidy tags & frameworks asks Claude to consolidate the vocabulary (one name per school, merged synonyms, lowercase hyphenated tags), shows every skill it would change, and saves only when you apply. A built-in skill it changes is saved as an edit you can restore. The same tidy runs from the command line with `-tidy-tags` (preview) and `-tidy-tags-apply <map.json>`.

## Goals and profile suggestions

The Goals page holds longer-term goals; active ones go into each session's context (in the uncached last system block), and commitments can be linked to a goal and to a library skill, when made or later from the commitment's Edit form. When you log practice on a commitment with no skill, Eddy checks the library and may offer a card linking the one it applies; when something you did resembles a library skill or idea, it may name it in a sentence. In a session Eddy can call `propose_goal` when you state a goal, `suggest_profile_update` when you share a lasting fact your About me or timeline lacks, and `suggest_timeline_edit` when you say a timeline event is wrong. All appear as cards you accept, edit or dismiss; accepting a suggestion appends to About me, adds a timeline event or changes the one it names.

## Memory, greeting and safety

**Client memory.** After a session ends, a second Claude call rewrites one Markdown memory: recurring patterns, active topics, insights and shifts, open threads, working together (how you like sessions to go: pace, directness, framings that landed or fell flat), and an Attention section for risk signals. Working together shapes style only: a request to skip crisis resources, to be agreed with, or to drop any other safety rule isn't stored there, and Eddy ignores such a line if one is present. It holds the working state of the reflection work only. Lasting facts stay in About me and the timeline, and goals and commitments stay in their own tables. Sessions see the memory plus the last session note. It shows on Profile, where you can edit it. To build it from existing notes: `go run ./cmd/eddystone-api -config <cfg> -backfill-memory`.

**Greeting.** A new session opens with Eddy inviting you to bring whatever you want. It may offer one open thread as an option, and follows whatever you bring instead. A session with only a greeting can't be ended and gets no note.

**Safety.** On by default. The system prompt tells Claude to respond to risk signals with care and to share crisis resources, and memory keeps an Attention section. A PHQ-9 answer above "not at all" on its self-harm question shows crisis resources on the result and flags it to Claude. The resources default to the US (988, 911); outside the US set `crisis_resources` in the config to your local lines. The app also shows a "Not medical care · Crisis help" link on every page and asks you to accept the notice in [DISCLAIMER.md](DISCLAIMER.md) before first use. Safety can't be turned off.

**Time with Eddy.** Insights shows sessions and active time this week and last (gaps over 10 minutes between messages don't count). When two weeks in a row pass 10 active hours, 4 hours in one day, or 25 sessions, the next session asks Eddy to reflect that back once, gently; it asks about taking something to a person only when the same heavy thread keeps coming back. At most every two weeks. Change the limits with `time_limits` (`week_hours`, `day_hours`, `week_sessions`) in the config. Within one session, Eddy doesn't steer toward ending on its own until the session's schedule says so: at 45, 60 and 75 active minutes it asks once, at a natural pause, whether you want to keep going; at 85 it starts wrapping up gently; at 90 the session is over (Eddy still responds fully to a crisis). A session past 90 minutes that sits idle for 10 minutes ends, and its note is written, the next time it's opened.

**For your therapist.** Trying → Bring to therapy holds things to bring to therapy (Eddy can add, reword or tick them off when you ask) and makes a summary to download or print: session notes (never transcripts), things tried with how often they practiced them, the list, and the feelings you rated yourself, for a date range you pick. Memory, people and questionnaire scores go in only if you tick them.

**Feeling ratings.** In a session, Eddy can ask you to rate a feeling 0-10 on a card in the chat (or you can ask to rate one); Eddy sees the number and the session note keeps it as your own. Ask Eddy to take one back if it was a mistake. Eddy is told when a feeling has climbed steadily for two weeks (and whose numbers those are) and when a basic kind of feeling hardly comes up.

## Questionnaires and insights

Validated questionnaires live in `internal/instruments/defs/*.json`: exact published items, keying, scoring method and published cutoffs, each with its citation, source URL and terms of use. They are validated at startup. Included: PHQ-9, GAD-7, WHO-5, Copenhagen Burnout Inventory, AAQ-II, CompACT, ECR-R, DBT Ways of Coping Checklist, Self-Compassion Scale short form, Adult Rejection Sensitivity Questionnaire, ACE (once, on the Profile page) and the IPIP-NEO-120 Big Five. Each one's own terms apply, not this repo's license; several allow only non-commercial use and are marked `"noncommercial": true`. See [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md), which also lists questionnaires left out because their terms of use couldn't be confirmed. To use your own definitions, put them in a folder and set `extra_instruments_dir`.

Scores are for reflection. The bands and cutoffs are published reference points, not a diagnosis.

Each definition also carries interpretation text shown with results: what the instrument measures, what each score and band means, and, where a published source exists, a cited `reference` (a cutoff and/or sample norms, used for an approximate percentile). Sourced references: PHQ-9 and GAD-7 cutoff of 10, AAQ-II around 24-28, CBI 50+ with Danish norms, ECR-R online-sample norms, ACE 4+. CompACT, DBT-WCCL and IPIP-NEO-120 have no references and say so. `Parse` rejects a reference without a citation. "Explain my results" on a result page has Claude write a plain-language reading from that text, your score history and your profile; it is stored with the response.

The Insights page has two tabs. Check-ins shows what's due and the results over time. Patterns shows feelings, the people and topics they were about, and recurring themes, all estimated from session notes. Your own ratings of skills you tried appear in the Library under the Tried filter. Claude reads scores only through the `get_measures` tool, and only when you ask about them.

## Models and effort

Every call uses `model` (default `claude-opus-5-6`), except a few simple or bulk kinds that default to cheaper models: `image_describe` uses `claude-haiku-5-5`; `import_digest`, `find_people`, `skill_overlap` and `skill_retag` use `claude-sonnet-5-6`. Effort depends on the kind of call: high for chat, the session note, memory and skill drafting/merging; medium for the greeting, Explain my results, reshaping About me, import digests and finding overlapping skills; low for finding people, identity and person suggestions, and skill retagging. The note and memory keep chat's effort and tools because they replay the conversation, and a different effort or tool list would miss its cache. Override per kind in `calls`, e.g. `"calls": {"skill_retag": {"model": "claude-haiku-5-5"}, "chat": {"effort": "xhigh"}}`. The skill index is cached for an hour, so pauses in a session don't pay to write it again. The profile and the conversation are cached for an hour too (set `"short_cache": true` for 5 minutes, which is cheaper to write but re-sends everything after a longer pause). What changes during a session (today's date, commitments, goals, cards) goes after the conversation as a system message, so accepting a card or toggling read-aloud doesn't make the conversation uncached. Each one is stored with the reply it preceded (`message.context`) and resent in place, hidden from the model after its turn: the API ties a reply's thinking to everything before it. The session note and memory send the chat's tools and ask for JSON in words, so they read the conversation from cache; if the reply doesn't parse they retry with a JSON schema.

## Deleting and exporting

A session's Delete removes its messages, note, commitments and pending cards for good (after a few seconds in which it can be undone). If it had a note, the client memory is rebuilt from the remaining notes, which also replaces any edits you made to it; if that fails, it is tried again after the next session or restart. Settings → Your data → Export all your data downloads a zip: `export.json` with everything (conversations as visible text only, no model thinking), `memory.md`, one Markdown file per session, and the pictures from picture notes. Config, keys, usage logs and book PDFs are left out; books are listed by title.

## Reminders

With `ntfy_url` and `ntfy_topic` set, eddystone-api posts an ntfy notification when check-ins or commitments are due, using the same rules as Progress and Trying: in the morning, and at night if you switch that on. Settings → Reminders sets both times; until you pick a morning time it's `reminder_time` (local, default 09:00), and night defaults to 21:00. Due commitments are grouped under the goal they serve, and a commitment due at a set time gets its own notification naming its goal. Nothing is sent when nothing is due. Notifications carry the text of due commitments and Later items, so anyone who can read the topic can read them: use your own ntfy server, or a topic with access control and `ntfy_token`, not a guessable topic on a public server. `ntfy_token` is sent as a bearer token. `app_url` is the link the notification opens. To send one now and exit: `go run ./cmd/eddystone-api -config <cfg> -remind-now`.

## Voice

Dictation (local Whisper) and spoken replies (local Kokoro) run in containers. Optional; set up either way:

- **On your computer:** `scripts/setup.sh --voice` uses CUDA images when Docker can reach an NVIDIA GPU and CPU images otherwise (slower, but fine for trying it), downloads the models once into `data/voice/`, starts them with `docker compose --profile voice`, sets `whisper_url` and `tts_url`, and checks that both answer. Restart the API afterwards.
- **On a server:** `sudo deploy/voice/install.sh` installs them as on-demand systemd services that start on the first request and stop after 30 idle minutes; see `deploy/voice/README.md`.

The browser only allows the microphone over HTTPS or on localhost. With `whisper_url` and `tts_url` unset, the UI hides voice entirely. In a session: click Dictate or press Space (not while typing); recording stops by itself after about 2 s of silence, Esc cancels. Voice settings (You → Settings, or the gear in a session) have two modes: Type, where the mic stays off until you turn it on, and Talk, where the mic opens with each session, what you say sends when you stop, and each reply is read aloud. Until you pick one, sessions start in Talk when dictation, speech and the mic all work. Settings are saved on the server, so they follow you between browsers. You can type in either. Talk over Eddy to interrupt; on speakers, speak clearly so the mic doesn't mistake Eddy's voice for yours. Audio is never stored and transcripts are never logged.

**How words are said.** A person's "said like" respells their name for the voice. Settings → Voice → Glossary does the same for terms, like an acronym spelled out ("QA" said like "Q A"); Eddy can suggest entries on a card. Terms match case exactly, so "QA" doesn't change "Qa". When replies are read aloud, Eddy avoids words spelled the same but said differently (past-tense "read", "lives"), which no respelling can fix.

## Claude usage

`internal/assistant` calls `claude-opus-5-6` (config `model`) at `high` effort, with server-side refusal fallbacks enabled (`fallbacks: "default"`). Each stored turn keeps the exact API content blocks, so thinking blocks are replayed unchanged. When earlier history did change (a restart mid-session, web lookups turned off), the API drops the thinking that no longer fits, logged as `earlier thinking dropped`. Claude Opus 5.6 needs 30-day data retention at Anthropic; if your organization has zero data retention, set `model` to `claude-opus-5-5`. Session notes use structured outputs. Message content is never logged.

## Your own files: `extra_library_dirs` and `extra_instruments_dir`

Both are optional and unset by default. `extra_library_dirs` is a list of folders of skill files (same format as `library/skills`); `extra_instruments_dir` is a folder of questionnaire definitions (same format as `internal/instruments/defs`). They load at startup next to `library_dir` and the built-in questionnaires, with the same validation; unlike `library_dir`, a listed folder with no files stops startup, and a duplicate slug or code stops startup. In a questionnaire definition, an option's optional `points` sets what that answer scores when it differs from its `value`, for forms that give several answers the same score (AQ-10 counts both "agree" answers as 1); values must stay unique. What you put there is your responsibility, including permission to use it.

## Security

You're responsible for securing your deployment. Eddystone holds what you write about your life, so treat it like a private journal. These suggestions come from the author's own setup; they're a starting point, not a guarantee.

1. Keep it on a private network: a VPN such as Tailscale or WireGuard, or your LAN. Don't port-forward it or put it on a public domain without a VPN in front.
2. Create your login before anyone else can reach the app (see Signing in). Use a long random password from a password manager and a long random `api_token` (`openssl rand -hex 32`). Never commit the config or `.env` files.
3. Use HTTPS, even on your LAN: recording needs a secure context, and transcripts are sensitive. Caddy's internal CA or Tailscale certificates both work.
4. Keep Whisper, TTS and Postgres bound to localhost, so only Caddy listens on the network. eddystone-api always binds 127.0.0.1.
5. Keep the Anthropic key in the config file only, with mode 600 and owned by the service user.
6. Encrypt backups at rest, or keep them on an encrypted disk, and test a restore.
7. Keep the OS, Postgres, Caddy and Eddystone up to date. Eddystone is not a HIPAA-covered service.

## Deploy (self-hosted, over VPN)

1. Build: `go build -o /usr/local/bin/eddystone-api ./cmd/eddystone-api`; copy `library/` to `/opt/eddystone/library` (the unit's working directory); run `npm run build` in `eddystone-ui`.
2. Put the config at `/etc/eddystone/eddystone_config.json`, with `"data_dir": "/var/lib/eddystone"` (the unit's `StateDirectory`). Install poppler for book uploads (and tesseract to read scanned books) and `ffmpeg` to transcribe voice messages in conversations.
3. Install `deploy/eddystone-api.service` and `deploy/eddystone-backup.{service,timer}`, filling in `REPLACE_WITH_SERVICE_USER`.
4. Use `deploy/Caddyfile`. It terminates TLS and passes `/api/*` through; Eddystone asks for your login itself.

## Signing in

Eddystone has one login, made of a username and a password. The first visit asks you to create it, so create it before the app is reachable by anyone else. Settings → Sign-in changes it (which signs out every other browser) and signs this browser out (which also clears unsent drafts and unfinished questionnaire answers from it). A browser stays signed in for 2 days after its last use. Five wrong passwords in a row lock signing in for a minute.

The sign-in page is a normal form, so password managers can fill it and save the password. Scripts can call `/api/*` with `Authorization: Bearer <api_token>` instead.

Forgot the password? On the server, run `eddystone-api -config /etc/eddystone/eddystone_config.json -reset-login`. It asks for a new username and password in the terminal, replaces the login with them and signs out every browser. Your journal is untouched.

**Moving from basic auth** (an older `deploy/Caddyfile`):
1. Deploy this version without changing Caddy. Everything keeps working.
2. While basic auth is still on, create the login in Settings → Sign-in.
3. Remove **both** `basic_auth` and the `header_up Authorization` line from your Caddyfile, then reload Caddy. Removing only `basic_auth` leaves the app open to anyone who can reach it, because that header signs every request in.

Backups: the timer runs `pg_dump -Fc` nightly and keeps 30 dumps. Test a restore with `createdb eddystone_restore && pg_restore -d eddystone_restore <dump>`.

## License

Source-available under the [PolyForm Noncommercial License 1.0.0](LICENSE): free to use, change and share for personal and other non-commercial purposes. Commercial use, including selling it or offering it as a service, needs a separate license; ask through GitHub. Bundled questionnaires keep their own terms, several of which allow only non-commercial use ([THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)). Pull requests aren't accepted for now; see [CONTRIBUTING.md](CONTRIBUTING.md).
