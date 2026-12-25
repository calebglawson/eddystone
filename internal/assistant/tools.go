package assistant

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"eddystone/internal/database"
	"eddystone/internal/instruments"
	"eddystone/internal/library"

	"github.com/lib/pq"
)

// searchResultLimit caps one search_history result (~2k tokens), since tool
// results are replayed on every later request in the session.
const searchResultLimit = 8000

// shownCard is what a card tool tells Eddy. It names no id: Eddy refers to cards
// by what they're about, never by number.
const shownCard = "Shown to the user as a card. They can accept, edit or dismiss it."

// toolsFor is the tool list for a session: web tools only while webAllowed holds.
func (s *Service) toolsFor(ctx context.Context, sessionID int64) ([]Tool, error) {
	tools := s.tools()
	if s.Sources != nil {
		tools = append(tools, s.readSourceTool())
	}
	ok, err := s.webAllowed(ctx, sessionID)
	if err != nil || !ok {
		return tools, err
	}
	return append(tools, s.webToolDefs()...), nil
}

func (s *Service) tools() []Tool {
	searchHow := "Keyword search: use two or three distinctive words likely to appear (a name and a key word), " +
		"and try synonyms in a second search if the first finds nothing. "
	if s.store.Embedder != nil {
		searchHow = "It matches both words and meaning: describe the moment in a short phrase, with the name of anyone involved (\"felt left out at a family dinner\"). " +
			"Quotes and -word match exact words only. Results can include passages that are only loosely related, so check that one fits before you bring it up. "
	}
	return append([]Tool{
		{
			Name:   "propose_commitment",
			Strict: true,
			Description: "Offer the user one concrete thing to try before a later session. " +
				"Use it only after you have explored the situation and the user seems ready, at most once or twice a session. " +
				"When open_commitments shows the user at their limit of active ones, don't stack another: first ask whether one could be finished, dropped or parked in Later (suggest_commitment_update), or offer it knowing an accepted one will wait in Later. " +
				"When this week is at its limit, give a new one a due date past the next 7 days, or ask which of this week's could move. " +
				"The user sees a card they can accept, edit or dismiss.",
			Schema: map[string]any{
				"properties": map[string]any{
					"description": map[string]any{"type": "string", "description": "What to try, in the user's situation, in one or two sentences."},
					"skill_slug":  map[string]any{"type": []string{"string", "null"}, "description": "Slug of the library skill this applies, or null."},
					"due_on":      map[string]any{"type": []string{"string", "null"}, "description": "YYYY-MM-DD to check back, or null."},
					"due_time":    map[string]any{"type": []string{"string", "null"}, "description": "HH:MM (24-hour, their local time) only if they named a time of day; else null. Needs due_on."},
					"goal_id":     map[string]any{"type": []string{"integer", "null"}, "description": "Id of the active goal this serves, from active_goals, or null."},
				},
				"required": []string{"description", "skill_slug", "due_on", "due_time", "goal_id"},
			},
			Run: s.proposeCommitment,
		},
		{
			Name:   "propose_goal",
			Strict: true,
			Description: "Offer to record a goal the user has stated: a longer-term outcome they want, not a single next step (that is a commitment). " +
				"Only when they have said they want it, and not one already in active_goals. The user sees a card they can accept, edit or dismiss.",
			Schema: map[string]any{
				"properties": map[string]any{
					"title":       map[string]any{"type": "string", "description": "The goal in a short phrase, in the user's words where possible."},
					"why_md":      map[string]any{"type": "string", "description": "Why it matters to them, in one to three sentences, from what they said."},
					"target_on":   map[string]any{"type": []string{"string", "null"}, "description": "YYYY-MM-DD if they named a time frame, else null."},
					"target_time": map[string]any{"type": []string{"string", "null"}, "description": "HH:MM (24-hour, their local time) only if they named a time of day; else null. Needs target_on."},
					"commitment_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"},
						"description": "Ids from open_commitments that have no [goal #id] and clearly serve this goal. The card offers to link them when the goal is accepted. [] if none."},
				},
				"required": []string{"title", "why_md", "target_on", "target_time", "commitment_ids"},
			},
			Run: s.proposeGoal,
		},
		{
			Name:   "suggest_profile_update",
			Strict: true,
			Description: "Suggest adding a durable fact the user shared to their About me page or life timeline, so later sessions know it. " +
				"Only facts that will stay true (relationships, history, work, health, values, strengths, significant events), not today's mood, and not anything " +
				"already in about_the_user, life_timeline or pending_profile_suggestions. At most one or two per session; never in the middle of an emotional moment. " +
				"The user sees a card they can accept, edit or dismiss.",
			Schema: map[string]any{
				"properties": map[string]any{
					"kind":          map[string]any{"type": "string", "enum": []string{"about", "timeline"}, "description": "about: a paragraph for About me. timeline: a dated life event."},
					"about_text":    map[string]any{"type": "string", "description": "For about: the paragraph, written in first person as the user would. Empty for timeline."},
					"occurred_on":   map[string]any{"type": []string{"string", "null"}, "description": "For timeline: YYYY-MM-DD if known (use the first of the month or year when only that is known), else null."},
					"occurred_time": map[string]any{"type": []string{"string", "null"}, "description": "For timeline: HH:MM (24-hour) only if they said what time it happened; else null."},
					"period_label":  map[string]any{"type": "string", "description": "For timeline: a label like 'Summer 2014' or 'age 12' when there is no exact date; else empty."},
					"title":         map[string]any{"type": "string", "description": "For timeline: a short title. Empty for about."},
					"body_md":       map[string]any{"type": "string", "description": "For timeline: a sentence or two of detail. Empty for about."},
					"category":      map[string]any{"type": "string", "description": "For timeline: one word such as family, relationships, work, health, loss, move, education. Empty for about."},
					"reason":        map[string]any{"type": "string", "description": "One short sentence for the user on why this is worth keeping."},
				},
				"required": []string{"kind", "about_text", "occurred_on", "occurred_time", "period_label", "title", "body_md", "category", "reason"},
			},
			Run: s.suggestProfileUpdate,
		},
		{
			Name:        "offer_voice_choice",
			Description: "Show a card listing the voices replies can be read aloud in, each with a sample to play and a button to choose it. Use in a setup session, or when they ask about voices.",
			Schema:      map[string]any{"properties": map[string]any{}, "required": []string{}},
			Run:         s.offer("voice"),
		},
		{
			Name: "offer_measure",
			Description: "Show a card that opens a questionnaire for the user to take on its own page. Use when they want to take one, or in a setup session after explaining questionnaires. Never press. " +
				"The user has switched some questionnaires off; those are refused unless they asked for that one themselves.",
			Schema: map[string]any{
				"properties": map[string]any{
					"code":  map[string]any{"type": "string", "enum": s.instrumentCodes()},
					"asked": map[string]any{"type": "boolean", "description": "True only if the user asked to take this questionnaire."},
				},
				"required": []string{"code", "asked"},
			},
			Run: s.offer("questionnaire"),
		},
		{
			Name: "offer_rating",
			Description: "Show a card where the user rates how strong a feeling is right now, 0-10, with the feeling (and person or topic, if any) filled in. " +
				"Use it when a feeling is clearly present and a number would help, such as before and after a skill or a time practiced, or when they ask to rate one. " +
				"At most once or twice a session, never press, and not in the same reply as another card. Ask in your reply too, in a few words, so the card has context.",
			Schema: map[string]any{
				"properties": map[string]any{
					"feeling": map[string]any{"type": "string", "description": "The feeling in their words, such as anxiety or guilt."},
					"about":   map[string]any{"type": "string", "description": "The person or topic it's about, if any; else empty."},
				},
				"required": []string{"feeling"},
			},
			Run: s.offerRating,
		},
		{
			Name:        "read_person",
			Description: "Read the full profile and notes for someone listed in people, by their #id.",
			Schema: map[string]any{
				"properties": map[string]any{"person_id": map[string]any{"type": "integer"}},
				"required":   []string{"person_id"},
			},
			Run: s.readPerson,
		},
		{
			Name:        "read_timeline_events",
			Description: "Read the full text of one to five life_timeline events by their #id, when their details matter.",
			Schema: map[string]any{
				"properties": map[string]any{"ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "minItems": 1, "maxItems": 5}},
				"required":   []string{"ids"},
			},
			Run: s.readTimelineEvents,
		},
		{
			Name:   "suggest_person_update",
			Strict: true,
			Description: "Suggest adding someone to people, or changing what's known about someone already there: a corrected name, a nickname, " +
				"how their name is said, their relationship to the user, their pronouns, or their notes: a lasting fact to add, " +
				"or a rewrite of the notes that fixes, tidies or removes what's wrong or belongs elsewhere (read_person first, so nothing is lost by accident). " +
				"The user sees a card they can accept, edit or dismiss. Not for passing mentions or today's events. " +
				"If pending_profile_suggestions already has a card for them, this shows that card again rather than a new one.",
			Schema: map[string]any{
				"properties": map[string]any{
					"person_id":       map[string]any{"type": []string{"integer", "null"}, "description": "The #id from people to update, or null for someone new."},
					"name":            map[string]any{"type": "string", "description": "The name as the user spells it. Required for someone new; for an update, only to correct it, else empty."},
					"aliases":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Other names the user uses for them (nicknames, 'my sister') to add."},
					"heard_as":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Wrong spellings of their name you or dictation used, to add so they get corrected."},
					"say_as":          map[string]any{"type": "string", "description": "A sounds-like respelling if the user told you how the name is pronounced, word by word in the same order as the name; if only the first name is tricky, just its sounds-like (e.g. 'shi-VAWN'). Else empty."},
					"relationship":    map[string]any{"type": "string", "description": "Who they are to the user (e.g. 'older sister', 'manager'), or empty to leave as is."},
					"pronouns":        map[string]any{"type": "string", "description": "Only if the user said them, else empty."},
					"gender_identity": map[string]any{"type": "string", "description": "Only if the user said it, else empty."},
					"notes":           map[string]any{"type": "string", "description": "With notes_mode add: a lasting fact to add, in a sentence or two, or empty. With replace: the whole rewritten notes."},
					"notes_mode":      map[string]any{"type": "string", "enum": []string{"add", "replace"}, "description": "add (the usual) appends notes; replace swaps the existing notes for notes, so the user sees what goes before accepting."},
					"reason":          map[string]any{"type": "string", "description": "One short sentence for the user on why this is worth keeping."},
				},
				"required": []string{"person_id", "name", "aliases", "heard_as", "say_as", "relationship", "pronouns", "gender_identity", "notes", "notes_mode", "reason"},
			},
			Run: s.suggestPersonUpdate,
		},
		{
			Name:   "suggest_identity_update",
			Strict: true,
			Description: "Suggest saving the user's own name, how it's said, pronouns, gender identity, or what they'd like to call you, after they tell you. The user sees a card they can accept, edit or dismiss. " +
				"If pending_profile_suggestions already has the same identity card, this shows that card again rather than a new one.",
			Schema: map[string]any{
				"properties": map[string]any{
					"name":            map[string]any{"type": "string", "description": "What they'd like to be called, or empty to leave as is."},
					"say_as":          map[string]any{"type": "string", "description": "A sounds-like respelling if they told you how it's said, word by word in the same order as the name; if only the first name is tricky, just its sounds-like. Else empty."},
					"pronouns":        map[string]any{"type": "string", "description": "Only as they said them, else empty."},
					"gender_identity": map[string]any{"type": "string", "description": "Only as they said it, else empty."},
					"assistant_name":  map[string]any{"type": "string", "description": "A new name for you, only if they asked to call you something else, else empty."},
					"reason":          map[string]any{"type": "string", "description": "One short sentence for the user."},
				},
				"required": []string{"name", "say_as", "pronouns", "gender_identity", "assistant_name", "reason"},
			},
			Run: s.suggestIdentityUpdate,
		},
		{
			Name:   "suggest_term",
			Strict: true,
			Description: "Suggest a glossary entry after the user says the voice says a term wrong (such as an acronym read as a word), or that dictation keeps mishearing it (their words come through as some other word). It changes only how replies are read aloud and how dictation is corrected. " +
				"The user sees a card they can accept, edit or dismiss. If pending_profile_suggestions already has a card for the term, this shows that card again.",
			Schema: map[string]any{
				"properties": map[string]any{
					"term":     map[string]any{"type": "string", "description": "The term exactly as written, with its capitals (e.g. 'QA')."},
					"say_as":   map[string]any{"type": "string", "description": "How it should be said, as plain words the voice reads correctly (e.g. 'Q A', 'quality assurance', 'kates'); empty if the voice already says it right."},
					"heard_as": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "What dictation wrote instead of the term, exactly as it appeared in their message (e.g. 'Seafaces'); empty if it isn't misheard."},
					"reason":   map[string]any{"type": "string", "description": "One short sentence for the user."},
				},
				"required": []string{"term", "say_as", "heard_as", "reason"},
			},
			Run: s.suggestTerm,
		},
		{
			Name:   "suggest_commitment_update",
			Strict: true,
			Description: "Suggest closing out or changing one of the user's open commitments: marking it done or dropped with how it went, rewording it, moving its due date, or linking it to an active goal it serves or a library skill it applies. " +
				"Use it only when the user has told you how it went or asked to change it; never guess an outcome or a rating. " +
				"When marking it done without a rating from the user, make the card, then ask in your reply how helpful it was from 1 to 5; when they answer, call again with helpfulness to update the card. Don't ask for a rating when dropping it. " +
				"The user sees a card they can accept, edit or dismiss; nothing changes until they accept. Calling it again for the same commitment updates that card.",
			Schema: map[string]any{
				"properties": map[string]any{
					"commitment_id": map[string]any{"type": "integer", "description": "The #id from open_commitments or commitments_this_session (an accepted one)."},
					"status":        map[string]any{"type": "string", "enum": []string{"open", "done", "dropped", "later"}, "description": "done or dropped to close it out; later to park it (not active for now, frees a slot under their limit); open to leave it open (when only editing)."},
					"outcome_md":    map[string]any{"type": []string{"string", "null"}, "description": "How it went, in a sentence or two, close to the user's own words; null if they didn't say."},
					"helpfulness":   map[string]any{"type": []string{"integer", "null"}, "description": "1-5, only if the user gave a rating or clearly said how helpful it was; else null."},
					"description":   map[string]any{"type": []string{"string", "null"}, "description": "New wording, only if they asked to change it; else null."},
					"due_on":        map[string]any{"type": []string{"string", "null"}, "description": "New due date YYYY-MM-DD, only if they asked to move it; else null."},
					"due_time":      map[string]any{"type": []string{"string", "null"}, "description": "With due_on: the new time HH:MM (24-hour, their local time) if they named one, else null for none."},
					"goal_id":       map[string]any{"type": []string{"integer", "null"}, "description": "Link it to this goal, an id from active_goals: when it has no [goal #id] and clearly serves that goal, or they asked. Else null."},
					"skill_slug":    map[string]any{"type": []string{"string", "null"}, "description": "Link it to this library skill (not an idea): when it has no [skill] and clearly applies one, or they asked. Else null."},
					"reason":        map[string]any{"type": "string", "description": "One short sentence for the user."},
				},
				"required": []string{"commitment_id", "status", "outcome_md", "helpfulness", "description", "due_on", "due_time", "goal_id", "skill_slug", "reason"},
			},
			Run: s.suggestCommitmentUpdate,
		},
		{
			Name: "search_history",
			Description: "Full-text search of the user's imported therapy transcripts, personal therapy notes, conversations with people in their life, and past Eddystone sessions. " +
				"Use it when they refer to the past or a pattern seems familiar. " + searchHow +
				"Never tell them something wasn't discussed on the strength of one empty search.",
			Schema: map[string]any{
				"properties": map[string]any{
					"query": map[string]any{"type": "string", "description": "Search words; quotes for phrases, OR for alternatives, -word to exclude."},
					"sources": map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"transcripts", "notes", "conversations", "sessions"}},
						"description": "Where to search; an empty array means everywhere."},
				},
				"required": []string{"query", "sources"},
			},
			Run: s.searchHistory,
		},
		{
			Name:        "read_import",
			Description: "Read the summary of one imported transcript, conversation or note by its id from the imported_history list: summary, themes, insights, homework and key moments.",
			Schema: map[string]any{
				"properties": map[string]any{"document_id": map[string]any{"type": "integer"}},
				"required":   []string{"document_id"},
			},
			Run: s.readImport,
		},
		{
			Name: "start_debrief",
			Description: "Make this session a debrief of one therapy session transcript or conversation, by its id from imported_history or not_yet_discussed. " +
				"Its summary and, within limits, full text then appear in debrief. Call it when they want to talk one through.",
			Schema: map[string]any{
				"properties": map[string]any{"document_id": map[string]any{"type": "integer"}},
				"required":   []string{"document_id"},
			},
			Run: s.startDebrief,
		},
		{
			Name:        "set_debrief_offers",
			Description: "Turn on or off your offers, at the start of a session, to debrief a new therapy session or conversation. Call it when they say whether they want these offers.",
			Schema: map[string]any{
				"properties": map[string]any{"enabled": map[string]any{"type": "boolean"}},
				"required":   []string{"enabled"},
			},
			Run: s.setDebriefOffers,
		},
		{
			Name: "find_skills",
			Description: "Search the library for skills (techniques with steps) and ideas (what a book means by a schema, style, mode or list) that fit a need. Returns the best matches in full (steps for a skill, pitfalls, example, sources) and other candidates by slug. " +
				"Call it before suggesting a library skill or explaining a framework's idea.",
			Schema: map[string]any{
				"properties": map[string]any{
					"need": map[string]any{"type": "string", "description": "The situation and what they want from it, in general terms and without names, e.g. \"saying no to extra work from a manager without guilt\"."},
				},
				"required": []string{"need"},
			},
			Run: s.findSkills,
		},
		{
			Name:        "read_skill",
			Description: "Read the full entry (steps for a skill, pitfalls, example, sources) for one to three library entries: candidates find_skills listed, or a commitment's [skill: slug].",
			Schema: map[string]any{
				"properties": map[string]any{
					"slugs": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "One to three library slugs."},
				},
				"required": []string{"slugs"},
			},
			Run: s.readSkill,
		},
		{
			Name: "read_track_record",
			Description: "Look up what the user finished or let go of, which your context leaves out: done and dropped commitments with how they went and their helpfulness rating, achieved and dropped goals, or bring-to-therapy items they resolved. Newest first. " +
				"Call it before proposing a commitment or goal like ones they may have tried, or when they ask what they've tried or how something went. Not every turn.",
			Schema: map[string]any{
				"properties": map[string]any{
					"kind":       map[string]any{"type": "string", "enum": []string{"commitments", "goals", "therapy_items"}},
					"skill_slug": map[string]any{"type": []string{"string", "null"}, "description": "Commitments: only those using this skill."},
					"goal_id":    map[string]any{"type": []string{"integer", "null"}, "description": "Commitments linked to this goal, or this goal."},
					"query":      map[string]any{"type": "string", "description": "Words that must all appear, such as sleep or walk; empty for any."},
					"limit":      map[string]any{"type": "integer", "description": "How many, newest first; default 15, at most 40."},
				},
				"required": []string{"kind"},
			},
			Run: s.readTrackRecord,
		},
		{
			Name: "get_patterns",
			Description: "How their feelings and themes changed over time, month by month, from session notes: each feeling's count and average intensity, who or what they were about, and the top themes by quarter. " +
				"Call it when they ask how things with someone, or a feeling, have changed over time. Intensities are estimates from their words unless they rated them; say so.",
			Schema: map[string]any{
				"properties": map[string]any{
					"person_id": map[string]any{"type": []string{"integer", "null"}, "description": "Only feelings about this person, by id from people."},
					"feeling":   map[string]any{"type": "string", "description": "Only feelings whose name contains this, such as guilt; empty for all."},
					"months":    map[string]any{"type": "integer", "description": "How far back; default 12, at most 36."},
				},
				"required": []string{},
			},
			Run: s.getPatterns,
		},
		{
			Name: "get_measures",
			Description: "Look up the user's validated questionnaire results: latest and previous score and date (or every result, newest first, with history), what each score means, published bands, cutoffs and sample norms with percentiles, and the reading shown on their results page. " +
				"Only call this when the user asks about their scores, symptoms over time, or progress.",
			Schema: map[string]any{
				"properties": map[string]any{
					"codes": map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": s.instrumentCodes()},
						"description": "Instruments to look up; an empty array means all taken so far."},
					"history": map[string]any{"type": "boolean", "description": "List every result, not just the latest two: for questions about the longer trend."},
				},
				"required": []string{"codes"},
			},
			Run: s.getMeasures,
		},
		// Not strict, though they save data: the strict grammar is near its size limit (see Tool.Strict).
		// Their few fields are checked in Run.
		{
			Name: "log_practice",
			Description: "Record one time the user practised an open commitment: a rehearsal, an attempt, one go at it. " +
				"Call it when they tell you they did it, once per occasion; the times already logged show on the commitment in open_commitments. Saved straight away; they can delete it on their Trying page.",
			Schema: map[string]any{
				"properties": map[string]any{
					"commitment_id": map[string]any{"type": "integer", "description": "The #id from open_commitments or commitments_this_session (an accepted one)."},
					"done_on":       map[string]any{"type": []string{"string", "null"}, "description": "YYYY-MM-DD it happened, or null for today."},
					"note":          map[string]any{"type": "string", "description": "What happened in a sentence or two, close to their words: what they did, what their body did, how it went."},
					"target_times":  map[string]any{"type": []string{"integer", "null"}, "description": "How many times the commitment asks for, if it names a number and none is set yet (or they change it); else null."},
				},
				"required": []string{"commitment_id", "done_on", "note", "target_times"},
			},
			Run: s.logPractice,
		},
		{
			Name: "add_therapy_item",
			Description: "Add something to the user's bring-to-therapy list, to raise with their therapist. " +
				"Only when they want to take it to therapy, or you offered to set it aside and they agreed; not just because it's heavy. Check bring_to_therapy first so it isn't added twice. " +
				"Saved straight away; they see, edit and tick off the list under Bring to therapy on their Trying page.",
			Schema: map[string]any{
				"properties": map[string]any{
					"item": map[string]any{"type": "string", "description": "One short line they'd recognise later without the session, in their words where possible."},
				},
				"required": []string{"item"},
			},
			Run: s.addTherapyItem,
		},
		{
			Name: "update_therapy_item",
			Description: "Change an item on the user's bring-to-therapy list: tick it off as brought (they raised it with their therapist) or dropped (no longer needed), " +
				"or reword it (status open, with item). To merge two, reword one to cover both and drop the other. " +
				"Only after they've said yes to it; never on your own reading of a transcript.",
			Schema: map[string]any{
				"properties": map[string]any{
					"id":     map[string]any{"type": "integer", "description": "The item's #id from bring_to_therapy."},
					"status": map[string]any{"type": "string", "enum": []string{"open", "brought", "dropped"}, "description": "open keeps it on the list (with item, to reword it)."},
					"item":   map[string]any{"type": "string", "description": "New wording, only if they asked to change it; else leave out."},
				},
				"required": []string{"id", "status"},
			},
			Run: s.updateTherapyItem,
		},
		{
			Name: "note_safety_concern",
			Description: "Call once when they say something suggesting they may harm themselves or someone else, or that they are in danger, alongside your reply. " +
				"It saves nothing they said; it turns off web lookups for the rest of the session.",
			Schema: map[string]any{"properties": map[string]any{}, "required": []string{}},
			Run: func(ctx context.Context, sessionID int64, _ json.RawMessage, _ func(Event)) (string, error) {
				if err := s.store.NoteSafetyConcern(ctx, sessionID); err != nil {
					return "", err
				}
				return "Noted. Stay with them; web lookups are off for this session.", nil
			},
		},
	}, s.cardToolDefs()...)
}

func (s *Service) instrumentCodes() []string {
	var codes []string
	for _, d := range s.instr.All() {
		codes = append(codes, d.Code)
	}
	return codes
}

// measureHistoryMax caps how many results of one questionnaire get_measures lists with history.
const measureHistoryMax = 52

func (s *Service) getMeasures(ctx context.Context, _ int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		Codes   []string `json:"codes"`
		History bool     `json:"history"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	if len(in.Codes) == 0 {
		in.Codes = s.instrumentCodes()
	}
	n := int64(2)
	if in.History {
		n = measureHistoryMax
	}
	emit(Event{Type: "tool", Text: "Looked at your measures"})
	var b strings.Builder
	for _, code := range in.Codes {
		d, ok := s.instr.Get(code)
		if !ok {
			return "", fmt.Errorf("unknown instrument %q", code)
		}
		rs, err := s.store.LatestResponses(ctx, code, n)
		if err != nil {
			return "", err
		}
		if len(rs) == 0 {
			if len(in.Codes) < len(s.instrumentCodes()) {
				fmt.Fprintf(&b, "%s: not taken yet.\n", d.Name)
			}
			continue
		}
		fmt.Fprintf(&b, "%s\n", d.Name)
		if d.About != "" {
			fmt.Fprintf(&b, "  %s\n", oneLine(d.About))
		}
		defs := map[string]instruments.ScoreDef{}
		for _, sc := range d.Scores {
			defs[sc.Code] = sc
			if sc.Parent == "" && (sc.Description != "" || len(sc.Bands) > 0 || sc.Reference != nil) {
				writeScoreGuide(&b, sc, "  ")
			}
		}
		for i, r := range rs {
			res := r.Scores.Result
			label := "latest"
			if i == 1 {
				label = "previous"
			} else if i > 1 {
				label = "earlier"
			}
			fmt.Fprintf(&b, "  %s (%s):", label, r.CompletedAt.In(s.store.Location(ctx)).Format("2006-01-02"))
			for _, sc := range res.Scores {
				if sc.Parent != "" {
					continue
				}
				fmt.Fprintf(&b, " %s %g (range %g-%g", sc.Name, sc.Raw, sc.Min, sc.Max)
				if sc.Band != "" {
					fmt.Fprintf(&b, ", %s; bands from %s", sc.Band, sc.BandSource)
				}
				if p, ok := defs[sc.Code].Reference.Percentile(sc.Raw); ok {
					fmt.Fprintf(&b, ", about the %s percentile of the norms sample", ordinal(p))
				}
				b.WriteString(");")
			}
			if res.SafetyConcern && i > 1 {
				b.WriteString(" Self-harm question answered above its lowest option then.")
			} else if res.SafetyConcern {
				b.WriteString(" They answered a self-harm question above its lowest option: check in gently about their safety and share crisis resources.")
			}
			b.WriteString("\n")
		}
		if e := rs[0].ExplanationMd; e != nil && *e != "" {
			fmt.Fprintf(&b, "  Reading shown with the latest result on their results page (written earlier by you):\n%s\n", *e)
		}
	}
	if b.Len() == 0 {
		return "No questionnaires taken yet.", nil
	}
	return b.String(), nil
}

func (s *Service) proposeCommitment(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		Description string  `json:"description"`
		SkillSlug   *string `json:"skill_slug"`
		DueOn       *string `json:"due_on"`
		DueTime     *string `json:"due_time"`
		GoalID      *int64  `json:"goal_id"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	in.Description = strings.TrimSpace(in.Description)
	if in.Description == "" {
		return "", errors.New("description is required")
	}
	if in.SkillSlug != nil {
		sk, ok := s.lib.Get().Get(*in.SkillSlug)
		if !ok {
			return "", fmt.Errorf("unknown skill_slug %q; use a library slug or null", *in.SkillSlug)
		}
		if sk.Idea {
			return "", fmt.Errorf("%q is an idea, with no steps to practice; link a skill or null", *in.SkillSlug)
		}
	}
	due, err := parseDay(in.DueOn, "due_on")
	if err != nil {
		return "", err
	}
	dueTime, err := parseClock(in.DueTime, "due_time")
	if err != nil {
		return "", err
	}
	if in.GoalID != nil {
		if _, err := s.store.Goal(ctx, *in.GoalID); err != nil {
			return "", fmt.Errorf("unknown goal_id %d; use an id from active_goals or null", *in.GoalID)
		}
	}
	if err := s.checkCommitment(ctx, sessionID, in.Description); err != nil {
		return "", err
	}
	c, err := s.store.CreateCommitment(ctx, sessionID, in.SkillSlug, in.Description, due, dueTime, in.GoalID)
	if err != nil {
		return "", errors.New("could not save the commitment")
	}
	emit(Event{Type: "commitment", Commitment: &c})
	return shownCard, nil
}

func parseDay(v *string, field string) (*database.Day, error) {
	if v == nil || *v == "" {
		return nil, nil
	}
	d, err := database.ParseDay(*v)
	if err != nil {
		return nil, fmt.Errorf("%s must be YYYY-MM-DD or null", field)
	}
	return &d, nil
}

func parseClock(v *string, field string) (*database.Clock, error) {
	if v == nil || *v == "" {
		return nil, nil
	}
	c, err := database.ParseClock(*v)
	if err != nil {
		return nil, fmt.Errorf("%s must be HH:MM (24-hour) or null", field)
	}
	return &c, nil
}

func (s *Service) proposeGoal(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		Title         string  `json:"title"`
		WhyMd         string  `json:"why_md"`
		TargetOn      *string `json:"target_on"`
		TargetTime    *string `json:"target_time"`
		CommitmentIDs []int64 `json:"commitment_ids"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return "", errors.New("title is required")
	}
	if err := s.checkGoal(ctx, sessionID, in.Title); err != nil {
		return "", err
	}
	target, err := parseDay(in.TargetOn, "target_on")
	if err != nil {
		return "", err
	}
	targetTime, err := parseClock(in.TargetTime, "target_time")
	if err != nil {
		return "", err
	}
	links := pq.Int64Array{}
	for _, id := range in.CommitmentIDs {
		cm, err := s.store.Commitment(ctx, id)
		if err != nil || cm.Status != database.CommitmentStatusActive || cm.GoalID != nil {
			return "", fmt.Errorf("commitment #%d is not an open commitment without a goal; list only ids from open_commitments with no [goal #id]", id)
		}
		if !slices.Contains(links, id) {
			links = append(links, id)
		}
	}
	g, err := s.store.CreateGoal(ctx, database.Goal{SessionID: &sessionID, Title: in.Title, WhyMd: strings.TrimSpace(in.WhyMd), Status: "proposed", TargetOn: target, TargetTime: targetTime, LinkCommitmentIDs: links})
	if err != nil {
		return "", errors.New("could not save the goal")
	}
	emit(Event{Type: "goal", Goal: &g})
	return shownCard, nil
}

func (s *Service) suggestProfileUpdate(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		Kind         string  `json:"kind"`
		AboutText    string  `json:"about_text"`
		OccurredOn   *string `json:"occurred_on"`
		OccurredTime *string `json:"occurred_time"`
		PeriodLabel  string  `json:"period_label"`
		Title        string  `json:"title"`
		BodyMd       string  `json:"body_md"`
		Category     string  `json:"category"`
		EventID      *int64  `json:"timeline_event_id"`
		Reason       string  `json:"reason"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	p := database.Suggestion{SessionID: &sessionID, Kind: database.SuggestionKind(in.Kind), Reason: strings.TrimSpace(in.Reason)}
	switch in.Kind {
	case "about":
		p.AboutText = strings.TrimSpace(in.AboutText)
		if p.AboutText == "" {
			return "", errors.New("about_text is required for kind about")
		}
	case "timeline":
		occurred, err := parseDay(in.OccurredOn, "occurred_on")
		if err != nil {
			return "", err
		}
		if p.OccurredTime, err = parseClock(in.OccurredTime, "occurred_time"); err != nil {
			return "", err
		}
		p.OccurredOn, p.PeriodLabel, p.Title, p.BodyMd, p.Category = occurred, strings.TrimSpace(in.PeriodLabel), strings.TrimSpace(in.Title), strings.TrimSpace(in.BodyMd), strings.TrimSpace(in.Category)
		if p.Title == "" {
			return "", errors.New("title is required for kind timeline")
		}
		if in.EventID != nil {
			events, err := s.store.Timeline(ctx)
			if err != nil {
				return "", err
			}
			if !slices.ContainsFunc(events, func(e database.TimelineEvent) bool { return e.ID == *in.EventID }) {
				return "", fmt.Errorf("no timeline event #%d", *in.EventID)
			}
			p.TimelineEventID = in.EventID
		}
	default:
		return "", errors.New("kind must be about or timeline")
	}
	if err := s.checkSuggestion(ctx, sessionID, string(p.Kind), func(o database.Suggestion) bool {
		return o.Kind == p.Kind && similar(o.AboutText+" "+o.Title, p.AboutText+" "+p.Title)
	}); err != nil {
		return "", err
	}
	saved, err := s.store.CreateSuggestion(ctx, p)
	if err != nil {
		return "", errors.New("could not save the suggestion")
	}
	emit(Event{Type: "suggestion", Suggestion: &saved})
	return shownCard, nil
}

func (s *Service) searchHistory(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		Query   string   `json:"query"`
		Sources []string `json:"sources"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	if strings.TrimSpace(in.Query) == "" {
		return "", errors.New("query is required")
	}
	src := database.SearchSources{}
	for _, x := range in.Sources {
		switch x {
		case "transcripts":
			src.Transcripts = true
		case "notes":
			src.Notes = true
		case "sessions":
			src.Sessions = true
		case "conversations":
			src.Conversations = true
		}
	}
	if src == (database.SearchSources{}) {
		src = database.SearchSources{Transcripts: true, Notes: true, Sessions: true, Conversations: true}
	}
	emit(Event{Type: "tool", Text: fmt.Sprintf("Searched your history for %q", in.Query)})
	hits, partial, err := s.store.SearchHistory(ctx, in.Query, src, sessionID, 6)
	if err != nil {
		return "", fmt.Errorf("search failed: %w", err)
	}
	return FormatHits(hits, partial, searchResultLimit), nil
}

const (
	noHits      = "No matches for these words. That doesn't mean it never came up: they may have put it differently. Search again with fewer words or synonyms before telling them it isn't there."
	partialHits = "No passage had all those words; these match some of them or are close in meaning, best first. Some may be unrelated:\n\n"
)

// FormatHits renders search results within limit characters, sharing the budget
// evenly. partial means the hits match only some of the query's words.
func FormatHits(hits []database.SearchHit, partial bool, limit int) string {
	if len(hits) == 0 {
		return noHits
	}
	var b strings.Builder
	if partial {
		b.WriteString(partialHits)
		limit -= len(partialHits)
	}
	per := limit / len(hits)
	for _, h := range hits {
		label := map[string]string{"transcript": "Therapy transcript", "personal_note": "Personal note", "conversation": "Conversation", "session": "Eddystone session"}[h.Source]
		head := fmt.Sprintf("[%s #%d %q", label, h.RefID, h.Title)
		if h.Date != nil {
			head += " " + h.Date.Format("2006-01-02")
		}
		if h.StartSeconds != nil {
			head += fmt.Sprintf(", about %d min in", *h.StartSeconds/60)
		}
		if h.Speaker != nil {
			head += ", " + *h.Speaker
		}
		head += "]\n"
		text := oneLine(h.Text)
		if room := per - len(head) - 2; len(text) > room {
			// Cut on a byte budget, then drop any rune split by the cut; "…" is 3 bytes.
			text = strings.ToValidUTF8(text[:max(room-3, 0)], "") + "…"
		}
		b.WriteString(head)
		b.WriteString(text)
		b.WriteString("\n\n")
	}
	return strings.TrimSpace(b.String())
}

func (s *Service) readImport(ctx context.Context, _ int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		DocumentID int64 `json:"document_id"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	d, err := s.store.Document(ctx, in.DocumentID)
	if err != nil || d.Status != "digested" {
		return "", fmt.Errorf("no summarized import with id %d", in.DocumentID)
	}
	emit(Event{Type: "tool", Text: fmt.Sprintf("Read the summary of %q", d.Title)})
	return fmt.Sprintf("%s (%s)\n%s", d.Title, d.Kind, d.Digest), nil
}

// maxSkillsPerRead matches the role prompt's "one to three skills" advice and
// keeps each result small, since tool results are replayed for the rest of the session.
const maxSkillsPerRead = 3

func (s *Service) readSkill(ctx context.Context, _ int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		Slugs []string `json:"slugs"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	if len(in.Slugs) == 0 || len(in.Slugs) > maxSkillsPerRead {
		return "", fmt.Errorf("give one to %d slugs, got %d", maxSkillsPerRead, len(in.Slugs))
	}
	lib := s.lib.Get()
	entries := make([]string, 0, len(in.Slugs))
	titles := make([]string, 0, len(in.Slugs))
	for _, slug := range in.Slugs {
		sk, ok := lib.Get(slug)
		if !ok {
			return "", fmt.Errorf("no entry with slug %q in the library; find_skills searches it", slug)
		}
		entries = append(entries, library.RenderSkill(sk))
		titles = append(titles, sk.Title)
	}
	records, err := s.skillRecords(ctx, in.Slugs)
	if err != nil {
		return "", err
	}
	for i, slug := range in.Slugs {
		if r := records[slug]; r != "" {
			entries[i] += r + "\n"
		}
	}
	emit(Event{Type: "tool", Text: "Read from the library: " + strings.Join(titles, ", ")})
	return strings.Join(entries, "\n"), nil
}

func (s *Service) readTimelineEvents(ctx context.Context, _ int64, input json.RawMessage, _ func(Event)) (string, error) {
	var in struct {
		IDs []int64 `json:"ids"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	if len(in.IDs) == 0 || len(in.IDs) > 5 {
		return "", errors.New("give one to five ids")
	}
	events, err := s.store.Timeline(ctx)
	if err != nil {
		return "", errors.New("could not read the timeline")
	}
	var b strings.Builder
	for _, id := range in.IDs {
		i := slices.IndexFunc(events, func(e database.TimelineEvent) bool { return e.ID == id })
		if i < 0 {
			fmt.Fprintf(&b, "#%d: no such timeline event\n\n", id)
			continue
		}
		e := events[i]
		fmt.Fprintf(&b, "#%d [%s] %s", e.ID, timelineWhen(e), e.Title)
		if e.Category != "" {
			fmt.Fprintf(&b, " (%s)", e.Category)
		}
		b.WriteString("\n")
		b.WriteString(cmp.Or(strings.TrimSpace(e.BodyMd), "(No details.)"))
		b.WriteString("\n\n")
	}
	return strings.TrimSpace(b.String()), nil
}

func (s *Service) readPerson(ctx context.Context, _ int64, input json.RawMessage, _ func(Event)) (string, error) {
	var in struct {
		PersonID int64 `json:"person_id"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	p, err := s.store.Person(ctx, in.PersonID)
	if errors.Is(err, database.ErrNotFound) {
		return "", fmt.Errorf("no person #%d", in.PersonID)
	}
	if err != nil {
		return "", errors.New("could not read that person")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", p.Name)
	for _, f := range [][2]string{{"Also called", strings.Join(p.Aliases, ", ")}, {"Said like", p.SayAs}, {"Relationship", p.Relationship},
		{"Pronouns", p.Pronouns}, {"Gender identity", p.GenderIdentity}} {
		if f[1] != "" {
			fmt.Fprintf(&b, "%s: %s\n", f[0], f[1])
		}
	}
	if p.NotesMd != "" {
		b.WriteString("Notes:\n")
		b.WriteString(p.NotesMd)
		b.WriteString("\n")
	} else {
		b.WriteString("No notes yet.\n")
	}
	return b.String(), nil
}

func (s *Service) suggestPersonUpdate(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		PersonID *int64 `json:"person_id"`
		database.PersonFields
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	if in.PersonID == nil && strings.TrimSpace(in.Name) == "" {
		return "", errors.New("name is required for someone new")
	}
	if in.NotesMode != "replace" || in.PersonID == nil {
		in.NotesMode = "" // adding is the default, and someone new has nothing to replace
	}
	if in.PersonID != nil {
		if _, err := s.store.Person(ctx, *in.PersonID); err != nil {
			return "", fmt.Errorf("no person #%d", *in.PersonID)
		}
	}
	if in.PersonID == nil {
		people, err := s.store.People(ctx)
		if err != nil {
			return "", err
		}
		if p, ok := findPerson(people, in.Name); ok {
			return "", fmt.Errorf("%s is already in people as #%d; to change them, call again with person_id %d", p.Name, p.ID, p.ID)
		}
	}
	same := func(p database.Suggestion) bool {
		if p.Kind != "person" {
			return false
		}
		if in.PersonID != nil {
			return p.PersonID != nil && *p.PersonID == *in.PersonID
		}
		var f database.PersonFields
		return p.PersonID == nil && json.Unmarshal(p.Fields, &f) == nil && strings.EqualFold(strings.TrimSpace(f.Name), strings.TrimSpace(in.Name))
	}
	if msg, found, err := s.showExisting(ctx, sessionID, same, emit); found || err != nil {
		return msg, err
	}
	if err := s.checkSuggestion(ctx, sessionID, "person", same); err != nil {
		return "", err
	}
	return s.suggest(ctx, database.Suggestion{SessionID: &sessionID, Kind: "person", PersonID: in.PersonID, Reason: in.Reason}, in.PersonFields, emit)
}

func (s *Service) suggestIdentityUpdate(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		database.Identity
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	id := in.Identity
	if strings.TrimSpace(id.Name+id.SayAs+id.Pronouns+id.GenderIdentity+id.AssistantName) == "" {
		return "", errors.New("nothing to suggest: every field is empty")
	}
	same := func(p database.Suggestion) bool {
		var f database.Identity
		return p.Kind == "identity" && json.Unmarshal(p.Fields, &f) == nil && f.Clean() == id.Clean()
	}
	if msg, found, err := s.showExisting(ctx, sessionID, same, emit); found || err != nil {
		return msg, err
	}
	return s.suggest(ctx, database.Suggestion{SessionID: &sessionID, Kind: "identity", Reason: in.Reason}, id, emit)
}

func (s *Service) suggestTerm(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		database.TermFields
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	f := in.TermFields.Clean()
	if !f.Complete() {
		return "", errors.New("term is required, with say_as or heard_as")
	}
	same := func(p database.Suggestion) bool {
		var g database.TermFields
		return p.Kind == database.SuggestionKindTerm && json.Unmarshal(p.Fields, &g) == nil && g.Clean().Term == f.Term
	}
	if msg, found, err := s.showExisting(ctx, sessionID, same, emit); found || err != nil {
		return msg, err
	}
	return s.suggest(ctx, database.Suggestion{SessionID: &sessionID, Kind: database.SuggestionKindTerm, Reason: in.Reason}, f, emit)
}

func (s *Service) suggestCommitmentUpdate(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		CommitmentID int64   `json:"commitment_id"`
		Status       string  `json:"status"`
		OutcomeMd    *string `json:"outcome_md"`
		Helpfulness  *int16  `json:"helpfulness"`
		Description  *string `json:"description"`
		DueOn        *string `json:"due_on"`
		DueTime      *string `json:"due_time"`
		GoalID       *int64  `json:"goal_id"`
		SkillSlug    *string `json:"skill_slug"`
		Reason       string  `json:"reason"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("input is not valid JSON: %w", err)
	}
	cm, err := s.store.Commitment(ctx, in.CommitmentID)
	if err != nil {
		return "", fmt.Errorf("no commitment #%d; use an id from open_commitments", in.CommitmentID)
	}
	if cm.Status != database.CommitmentStatusActive {
		return "", fmt.Errorf("commitment #%d is %s, not open; only open (accepted) commitments can be changed", cm.ID, cm.Status)
	}
	due, err := parseDay(in.DueOn, "due_on")
	if err != nil {
		return "", err
	}
	dueTime, err := parseClock(in.DueTime, "due_time")
	if err != nil {
		return "", err
	}
	blank := func(v *string) *string {
		if v == nil || strings.TrimSpace(*v) == "" {
			return nil
		}
		t := strings.TrimSpace(*v)
		return &t
	}
	var status *database.CommitmentStatus
	if in.Status != "" && in.Status != "open" {
		st := database.CommitmentStatus(in.Status)
		status = &st
	}
	if in.GoalID != nil {
		if g, err := s.store.Goal(ctx, *in.GoalID); err != nil || g.Status != database.GoalStatusActive {
			return "", fmt.Errorf("goal #%d is not an active goal; use an id from active_goals or null", *in.GoalID)
		}
		if cm.GoalID != nil && *cm.GoalID == *in.GoalID {
			in.GoalID = nil // already linked
		}
	}
	if in.SkillSlug = blank(in.SkillSlug); in.SkillSlug != nil {
		sk, ok := s.lib.Get().Get(*in.SkillSlug)
		if !ok {
			return "", fmt.Errorf("unknown skill_slug %q; use a library slug or null", *in.SkillSlug)
		}
		if sk.Idea {
			return "", fmt.Errorf("%q is an idea, with no steps to practice; link a skill or null", *in.SkillSlug)
		}
		if cm.SkillSlug != nil && *cm.SkillSlug == *in.SkillSlug {
			in.SkillSlug = nil // already linked
		}
	}
	ch := database.CommitmentChange{Status: status, OutcomeMd: blank(in.OutcomeMd), Helpfulness: in.Helpfulness, Description: blank(in.Description), DueOn: due, DueTime: dueTime, GoalID: in.GoalID, SkillSlug: in.SkillSlug}
	if err := ch.Validate(); err != nil {
		return "", err
	}
	raw, err := json.Marshal(ch)
	if err != nil {
		return "", err
	}
	pending, err := s.store.Suggestions(ctx, database.SuggestionFilter{Status: "proposed"})
	if err != nil {
		return "", err
	}
	for _, p := range pending {
		if p.Kind == database.SuggestionKindCommitment && p.CommitmentID != nil && *p.CommitmentID == cm.ID {
			updated, err := s.store.RefreshSuggestion(ctx, p.ID, sessionID, raw, strings.TrimSpace(in.Reason))
			if err != nil {
				return "", errors.New("could not update the card")
			}
			emit(Event{Type: "suggestion", Suggestion: &updated})
			return "Updated the card already waiting for this commitment. They can accept, edit or dismiss it.", nil
		}
	}
	return s.suggest(ctx, database.Suggestion{SessionID: &sessionID, Kind: database.SuggestionKindCommitment, CommitmentID: &cm.ID, Reason: in.Reason}, ch, emit)
}

// suggest saves an identity or person suggestion with fields and shows its card.
func (s *Service) suggest(ctx context.Context, p database.Suggestion, fields any, emit func(Event)) (string, error) {
	raw, err := json.Marshal(fields)
	if err != nil {
		return "", err
	}
	p.Fields, p.Reason = raw, strings.TrimSpace(p.Reason)
	saved, err := s.store.CreateSuggestion(ctx, p)
	if err != nil {
		return "", errors.New("could not save the suggestion")
	}
	emit(Event{Type: "suggestion", Suggestion: &saved})
	return shownCard, nil
}

// offerRating shows a card for the user to rate a feeling 0-10; what they save comes back in
// ratings_this_session.
func (s *Service) offerRating(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
	var in struct {
		Feeling string `json:"feeling"`
		About   string `json:"about"`
	}
	_ = json.Unmarshal(input, &in)
	feeling := strings.ToLower(strings.TrimSpace(in.Feeling))
	if feeling == "" {
		return "", errors.New("name the feeling to rate")
	}
	if err := checkRatingOffer(ctx); err != nil {
		return "", err
	}
	o, err := s.store.AddOffer(ctx, sessionID, string(database.OfferKindRating), feeling, strings.TrimSpace(in.About))
	if err != nil {
		return "", errors.New("could not show the card")
	}
	emit(Event{Type: "offer", Offer: &o})
	return "Shown to the user as a card. Their number, if they save one, arrives with their next message.", nil
}

// offer returns a tool that shows a voice or questionnaire card and remembers it for the session.
func (s *Service) offer(kind string) func(context.Context, int64, json.RawMessage, func(Event)) (string, error) {
	return func(ctx context.Context, sessionID int64, input json.RawMessage, emit func(Event)) (string, error) {
		var in struct {
			Code  string `json:"code"`
			Asked bool   `json:"asked"`
		}
		_ = json.Unmarshal(input, &in)
		if kind == "questionnaire" {
			if s.instr == nil {
				return "", errors.New("questionnaires are unavailable")
			}
			if _, ok := s.instr.Get(in.Code); !ok {
				return "", fmt.Errorf("unknown questionnaire %q", in.Code)
			}
			choices, err := s.store.MeasureChoices(ctx)
			if err != nil {
				return "", err
			}
			if !in.Asked && !instruments.Active(in.Code, choices) {
				return "", fmt.Errorf("the user has switched %s off; offer it only if they ask for it", in.Code)
			}
		}
		o, err := s.store.AddOffer(ctx, sessionID, kind, in.Code, "")
		if err != nil {
			return "", errors.New("could not show the card")
		}
		emit(Event{Type: "offer", Offer: &o})
		return "Shown to the user as a card.", nil
	}
}

// showExisting reports whether a still-pending card already matches, moving it
// into this session so the user sees it here. Finding one isn't a failure: the
// card is on screen, so whatever Eddy said about leaving one stays true.
func (s *Service) showExisting(ctx context.Context, sessionID int64, same func(database.Suggestion) bool, emit func(Event)) (string, bool, error) {
	pending, err := s.store.Suggestions(ctx, database.SuggestionFilter{Status: "proposed"})
	if err != nil {
		return "", false, err
	}
	for _, p := range pending {
		if !same(p) {
			continue
		}
		if p.SessionID == nil || *p.SessionID != sessionID {
			if moved, err := s.store.MoveSuggestion(ctx, p.ID, sessionID); err == nil {
				emit(Event{Type: "suggestion", Suggestion: &moved})
				return "A matching card was already waiting from an earlier session; it is now shown here for the user to accept, edit or dismiss. Nothing else to do.", true, nil
			}
		}
		return "A matching card is already showing from earlier in this session. Nothing else to do; if it needs changing, they can edit it.", true, nil
	}
	return "", false, nil
}

// ordinal writes 1st, 2nd, 3rd, 11th, 78th.
func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return fmt.Sprintf("%d%s", n, suffix)
}

// findPerson matches a name against people's names and aliases, ignoring case.
func findPerson(people []database.Person, name string) (database.Person, bool) {
	name = strings.TrimSpace(name)
	for _, p := range people {
		if strings.EqualFold(p.Name, name) || slices.ContainsFunc(p.Aliases, func(a string) bool { return strings.EqualFold(a, name) }) {
			return p, true
		}
	}
	return database.Person{}, false
}
