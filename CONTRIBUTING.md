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
| **Import and Export** (was History): recordings, transcripts, conversations, notes; adding a file is **import**, never upload or add | `/documents`, `/recordings` | `database.Document`, package `imports` | `document` |
| **Settings** (You tab): appearance, voice, debrief offers | `/settings` | `database.Settings` | `preference` |
| **Summarize** (again) | `POST /documents/:id/summarize`; the result is the `digest` field, status `digested` | `imports.Processor` | `document.digest` |
| **Tidy tags & frameworks** | `/library/tidy-tags/preview`, `/apply` | `authoring.TidyTags`; config call key `skill_retag` (kept so existing configs work) | `skill` |
| **Restore** an edited built-in skill | `POST /library/:slug/restore` | `restoreSkill` | deletes the `skill` row |

Leftover old names that are deliberate: the UI moves `eddy.*` localStorage keys to `eddystone.*` once on load (`src/main.tsx`), and `.gitignore` still blocks `.eddy_config.json` so an older checkout can't commit its database URL.
