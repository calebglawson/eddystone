# Contributing

Thanks for your interest. Eddystone is a personal project, and pull requests aren't accepted for now, so the author keeps the ability to license it differently later. Bug reports and suggestions are welcome as GitHub issues. Please don't include personal or health information in an issue.

## Glossary

The UI's words are the API's words. Database tables keep their original names, because renaming them needs a migration and nobody sees them. When you rename something, change the UI copy, the API routes and JSON, the Go and TypeScript types, and this table in the same change, in both repos.

| The UI says | API (routes, JSON) | Go | Database |
|---|---|---|---|
| **Eddy** is the assistant, **Eddystone** is the app | | | (some deployments keep an `eddy` database) |
| Questionnaire: **Check-ins** are the scheduled ones (Insights tab); **background** ones (Big Five, ACE) sit on Profile | `/questionnaires/*`, `questionnaire_code`, offer kind `questionnaire` | `handlers.questionnaire*`, `database.QuestionnaireResponse`; scoring lives in package `instruments` | `instrument_response`, `measure_choice` |
| **Insights** → Check-ins, Patterns | `/insights/patterns` | `handlers.patterns` | |
| **Trying**: goals, and commitments ("things to try") | `/goals`, `/commitments` | `Goal`, `Commitment` | `goal`, `commitment` |
| A commitment's **due date** (never "check-in") | `due_on` | `DueOn` | `due_on` |
| **Later** (was Someday): commitments parked until a slot frees | status `later`, `later_review_on` | `CommitmentStatusLater`, `LaterReviewOn` | `commitment.status = 'later'`, `someday_review_on` |
| **Times practiced** (was reps) | `/practices`, `/commitments/:id/practices`, `target_times`; Eddy's tools `log_practice`, `delete_practice` | `database.Practice` | `commitment_rep`, `target_reps` |
| **Imports** (was History, then Import and Export): recordings, transcripts, conversations, notes; adding a file is **import**, never upload or add | `/documents`, `/recordings` | `database.Document`, package `imports` | `document` |
| **Settings** (You tab): appearance, voice, debrief offers | `/settings` | `database.Settings` | `preference` |
| **Summarize** (again) | `POST /documents/:id/summarize`; the result is the `digest` field, status `digested` | `imports.Processor` | `document.digest` |
| **Tidy tags & approaches**; a skill's **approach** (ACT, DBT…) | `/library/tidy-tags/preview`, `/apply`; the field stays `framework`, as in the skill files' front matter | `authoring.TidyTags`, `Skill.Framework`; config call key `skill_retag` (kept so existing configs work) | `skill` |
| Library **entry**: a **skill** (has steps) or an **idea** (no `## Steps`: a schema, a style, a list a book defines); never "concept" | `/library`, `idea` on each entry | `library.Skill`, `Skill.Idea` (derived from the body), `Skill.Label()` | `skill` |
| **Restore** an edited built-in skill | `POST /library/:slug/restore` | `restoreSkill` | deletes the `skill` row |
| **Bring to therapy** (Trying tab): things to raise with a therapist | `/therapy-items` | `TherapyItem` | `therapy_item` |
| **Tidy with Eddy** (About me; was Reshape) | `POST /profile/tidy` | `assistant.TidyAbout`; config call key `reshape` (kept so existing configs work) | |
| **Eddy's notes**: what Eddy keeps between sessions (never "memory") | export section `memory` | | |
| A **session** is a conversation with Eddy; a therapy appointment you record is a **recording** | `/sessions`, `/recordings` | | |
| **Delete** your own record (with Undo), **Dismiss** a suggestion, **Drop** an active goal or commitment, **Discard** unsaved work, **Remove** a built-in skill from the library | | | |

Two wording rules that have no API name:

- Say **Eddy**, not Claude, except where the text tells you your data goes to Claude (the consent notice, explaining a questionnaire, drafting skills, summarizing imports). There it's a disclosure, so it names the model.
- Empty lists: "No {things} yet." for a list that grows with use, "Nothing {state}." for a queue that empties ("Nothing waiting.", "Nothing to tidy.").

Leftover old names that are deliberate: the UI moves `eddy.*` localStorage keys to `eddystone.*` once on load (`src/main.tsx`), and `.gitignore` still blocks `.eddy_config.json` so an older checkout can't commit its database URL.
