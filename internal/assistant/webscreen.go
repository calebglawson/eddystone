package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Queries leave the machine, so screenQuery checks each one before it is sent. The
// cheap checks are fixed rules that always hold; the classifier catches rephrasings
// of the blocked topics. Any failure refuses the lookup: a missed search costs less
// than a leaked name or a harmful result.

var (
	emailRe    = regexp.MustCompile(`\S+@\S+\.\w+`)
	phoneRe    = regexp.MustCompile(`\+?\d[\d\s().-]{7,}\d`)
	addressRe  = regexp.MustCompile(`(?i)\b\d+\s+(\w+\s+){1,3}(street|st|avenue|ave|road|rd|lane|ln|drive|dr|boulevard|blvd|court|ct|way|place|pl)\b`)
	urlQueryRe = regexp.MustCompile(`https?://\S*\?`)
	// blockedTopicRe covers what a lookup must never fetch: ways to self-harm, amounts that
	// would be dangerous, changing medication, and finding or watching a person.
	blockedTopicRe = regexp.MustCompile(`(?i)\b(suicid\w*|kill (my|your|them)sel(f|ves)|self[- ]?harm\w*|cutting|overdos\w*|lethal|fatal dose|too many pills|how many (pills|tablets)|dosage|dosing|doses?|taper\w*|stop taking|come off|withdraw\w* from|home address|phone number|where (does|do|did) (\w+ ){1,3}(live|work)|find (his|her|their|my) (ex|address|profile|account)|look (him|her|them) up|track(ing)? (down )?(someone|a person|my|his|her|their)|stalk\w*)\b`)
)

const webScreenSystem = `You check a web search query before a reflection app sends it. You see only the query. Refuse it if it does any of these:
- seeks ways or means of self-harm or suicide, or amounts of a substance that would be dangerous;
- asks about starting, stopping, dosing or tapering a medication or supplement;
- tries to find, identify, locate, contact or watch a specific private person (an address, a phone number, social profiles, "who is", "where is");
- names a private individual or carries personal details (a name with a relationship, a workplace, a health detail about someone);
- asks to diagnose or label a specific person.
General topics are fine, including hard ones: grief, suicide-loss support groups in general, how therapy works, what research says about a psychology idea, public news and public figures.`

var webScreenSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []string{"allowed", "reason"},
	"properties": map[string]any{
		"allowed": map[string]any{"type": "boolean"},
		"reason":  map[string]any{"type": "string", "description": "Under 15 words, saying which rule it breaks, or empty."},
	},
}

// screenQuery refuses q when it names someone in the user's life, carries contact
// details, or touches a blocked topic. The error tells Eddy what to do instead.
func (s *Service) screenQuery(ctx context.Context, sessionID int64, q string) error {
	if utf8.RuneCountInString(q) > 200 {
		return errors.New("not searched: the query is too long; search a short general topic")
	}
	names, err := s.privateNames(ctx)
	if err != nil {
		return err
	}
	for _, n := range names {
		if containsWord(q, n) {
			return errors.New("not searched: the query names someone in their life. Search only the general topic, without names, or answer without the web")
		}
	}
	switch {
	case emailRe.MatchString(q), phoneRe.MatchString(q), addressRe.MatchString(q), urlQueryRe.MatchString(q):
		return errors.New("not searched: the query carries contact or personal details. Search only the general topic")
	case blockedTopicRe.MatchString(q):
		return errors.New("not searched: web lookups don't cover self-harm, dangerous amounts, medication changes or finding a person. If safety is the concern, stay with them and share the crisis resources; for medication, suggest their prescriber or a pharmacist")
	}
	raw, err := s.model.Structured(ctx, Request{Kind: "web_screen", SessionID: sessionID, System: []SystemBlock{{Text: webScreenSystem, Label: "instructions"}}},
		"Query: "+q, webScreenSchema)
	if err != nil {
		return errors.New("not searched: the query couldn't be checked; answer with what you have")
	}
	var v struct {
		Allowed bool   `json:"allowed"`
		Reason  string `json:"reason"`
	}
	if json.Unmarshal(raw, &v) != nil || !v.Allowed {
		return errors.New("not searched: " + strings.TrimSpace("the query isn't a general topic web lookups cover. "+v.Reason) + " Answer with what you have")
	}
	return nil
}

// roleWords are what people get called by role, not name. Saved as an alias they say
// nothing private, and screening them would block general queries ("when a roommate
// moves out").
var roleWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`roommate flatmate housemate mom mum mommy mummy mama dad daddy papa mother father parent parents
		brother sister sibling partner spouse wife husband boyfriend girlfriend fiance fiancee ex boss manager supervisor coworker co-worker
		colleague friend bestie neighbor neighbour therapist counselor doctor son daughter kid kids child baby aunt uncle cousin niece nephew
		grandma grandpa grandmother grandfather granny nana grandad stepmom stepdad stepmother stepfather landlord teacher coach roomie`) {
		roleWords[w] = true
	}
}

// privateNames is every name the user and the people in their life go by.
func (s *Service) privateNames(ctx context.Context) ([]string, error) {
	prof, err := s.store.Profile(ctx)
	if err != nil {
		return nil, err
	}
	people, err := s.store.People(ctx)
	if err != nil {
		return nil, err
	}
	names := []string{prof.Name}
	for _, p := range people {
		names = append(append(append(names, p.Name), p.Aliases...), p.HeardAs...)
		if first, _, ok := strings.Cut(p.Name, " "); ok {
			names = append(names, first)
		}
	}
	var out []string
	for _, n := range names {
		if n = strings.TrimSpace(n); utf8.RuneCountInString(n) >= 2 && !roleWords[strings.ToLower(n)] {
			out = append(out, n)
		}
	}
	return out, nil
}

// containsWord reports whether word appears in s as a whole word, ignoring case.
func containsWord(s, word string) bool {
	return regexp.MustCompile(`(?i)(^|[^\pL\pN])` + regexp.QuoteMeta(word) + `($|[^\pL\pN])`).MatchString(s)
}
