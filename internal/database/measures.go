package database

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	tbl "eddystone/.gen/eddystone/public/table"

	. "github.com/go-jet/jet/v2/postgres"
)

// SetExplanation stores Claude's plain-language reading of one result.
func (s *Store) SetExplanation(ctx context.Context, code string, id int64, md string) error {
	res, err := tbl.InstrumentResponse.UPDATE(tbl.InstrumentResponse.ExplanationMd).SET(String(md)).
		WHERE(tbl.InstrumentResponse.ID.EQ(Int64(id)).AND(tbl.InstrumentResponse.InstrumentCode.EQ(String(code)))).ExecContext(ctx, s.db)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Responses lists one instrument's results, oldest first, for charts.
func (s *Store) Responses(ctx context.Context, code string) ([]QuestionnaireResponse, error) {
	out := []QuestionnaireResponse{}
	err := SELECT(responseCols).FROM(tbl.InstrumentResponse).WHERE(tbl.InstrumentResponse.InstrumentCode.EQ(String(code))).
		ORDER_BY(tbl.InstrumentResponse.CompletedAt.ASC()).QueryContext(ctx, s.db, &out)
	return out, err
}

// LatestResponses returns up to n newest results for an instrument.
func (s *Store) LatestResponses(ctx context.Context, code string, n int64) ([]QuestionnaireResponse, error) {
	out := []QuestionnaireResponse{}
	err := SELECT(responseCols).FROM(tbl.InstrumentResponse).WHERE(tbl.InstrumentResponse.InstrumentCode.EQ(String(code))).
		ORDER_BY(tbl.InstrumentResponse.CompletedAt.DESC()).LIMIT(n).QueryContext(ctx, s.db, &out)
	return out, err
}

// ScorePoint is one completed response's scores, as stored.
type ScorePoint struct {
	Date   time.Time
	Scores Scores
}

// ScoreHistory lists every response's scores by instrument, oldest first.
func (s *Store) ScoreHistory(ctx context.Context) (map[string][]ScorePoint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT instrument_code, completed_at, scores FROM instrument_response ORDER BY completed_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := map[string][]ScorePoint{}
	for rows.Next() {
		var code string
		var p ScorePoint
		if err := rows.Scan(&code, &p.Date, &p.Scores); err != nil {
			return nil, err
		}
		out[code] = append(out[code], p)
	}
	return out, rows.Err()
}

// StaleScores lists stored responses whose scores lack the current shape
// ({"scores": [...]}), so they can be re-scored from their saved answers.
func (s *Store) StaleScores(ctx context.Context) (map[int64]StaleResponse, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, instrument_code, answers FROM instrument_response WHERE NOT scores ? 'scores'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := map[int64]StaleResponse{}
	for rows.Next() {
		var id int64
		var r StaleResponse
		var answers []byte
		if err := rows.Scan(&id, &r.Code, &answers); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(answers, &r.Answers); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}

type StaleResponse struct {
	Code    string
	Answers map[int]int
}

func (s *Store) SetScores(ctx context.Context, id int64, scores any) error {
	b, err := json.Marshal(scores)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE instrument_response SET scores = $2::jsonb WHERE id = $1`, id, string(b))
	return err
}

type SkillHelpfulness struct {
	Slug      string   `json:"slug"`
	Completed int      `json:"completed"`
	Rated     int      `json:"rated"`
	Average   *float64 `json:"average"`
}

// SkillHelpfulness summarizes the user's own 1-5 ratings of completed commitments.
func (s *Store) SkillHelpfulness(ctx context.Context) ([]SkillHelpfulness, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT skill_slug, count(*), count(helpfulness), round(avg(helpfulness), 1)::float8
		FROM commitment WHERE status = 'done' AND skill_slug IS NOT NULL
		GROUP BY skill_slug ORDER BY count(*) DESC, skill_slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := []SkillHelpfulness{}
	for rows.Next() {
		var h SkillHelpfulness
		if err := rows.Scan(&h.Slug, &h.Completed, &h.Rated, &h.Average); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// SkillRead counts the times the assistant read one skill's full entry with read_skill.
type SkillRead struct {
	Slug       string    `json:"slug"`
	Title      string    `json:"title"`
	Sessions   int       `json:"sessions"`
	Reads      int       `json:"reads"`
	LastReadAt time.Time `json:"last_read_at"`
}

// SkillUse is how often skills came up in sessions: read_skill calls in the stored
// assistant turns, against the number of sessions the assistant spoke in.
type SkillUse struct {
	Sessions int         `json:"sessions"`
	Skills   []SkillRead `json:"skills"`
}

// SkillUse tallies read_skill calls by slug. Title is left for the caller to fill.
func (s *Store) SkillUse(ctx context.Context) (SkillUse, error) {
	out := SkillUse{Skills: []SkillRead{}}
	if err := s.db.QueryRowContext(ctx, `SELECT count(DISTINCT session_id) FROM message WHERE role = 'assistant'`).Scan(&out.Sessions); err != nil {
		return out, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT slug, count(DISTINCT m.session_id), count(*), max(m.created_at)
		FROM message m
		CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(m.blocks) = 'array' THEN m.blocks ELSE '[]' END) b
		CROSS JOIN LATERAL jsonb_array_elements_text(CASE WHEN jsonb_typeof(b->'input'->'slugs') = 'array' THEN b->'input'->'slugs' ELSE '[]' END) slug
		WHERE m.role = 'assistant' AND b->>'type' = 'tool_use' AND b->>'name' = 'read_skill'
		GROUP BY slug ORDER BY 2 DESC, 3 DESC, slug`)
	if err != nil {
		return out, err
	}
	defer rows.Close() //nolint:errcheck
	for rows.Next() {
		var r SkillRead
		if err := rows.Scan(&r.Slug, &r.Sessions, &r.Reads, &r.LastReadAt); err != nil {
			return out, err
		}
		out.Skills = append(out.Skills, r)
	}
	return out, rows.Err()
}

type ThemeCount struct {
	Theme   string         `json:"theme"`
	Total   int            `json:"total"`
	ByMonth map[string]int `json:"by_month"`
}

// ThemeCounts counts themes (case-insensitive, after theme_alias) across session
// notes and import digests by month, returning the most frequent.
func (s *Store) ThemeCounts(ctx context.Context, limit int) ([]ThemeCount, error) {
	rows, err := s.db.QueryContext(ctx, `
		WITH raw AS (
			SELECT lower(trim(theme)) AS theme, to_char(s.started_at AT TIME ZONE `+userTZ+`, 'YYYY-MM') AS month
			FROM session_note n JOIN session s ON s.id = n.session_id, unnest(n.themes) AS theme
			UNION ALL
			SELECT lower(trim(theme)), COALESCE(to_char(d.occurred_on, 'YYYY-MM'), to_char(d.created_at AT TIME ZONE `+userTZ+`, 'YYYY-MM'))
			FROM document d, jsonb_array_elements_text(d.digest->'themes') AS theme
			WHERE d.status = 'digested'
		), t AS (
			SELECT COALESCE(lower(trim(a.canonical)), raw.theme) AS theme, raw.month
			FROM raw LEFT JOIN theme_alias a ON a.theme = raw.theme
		), top AS (
			SELECT theme FROM t GROUP BY theme ORDER BY count(*) DESC, theme LIMIT $1
		)
		SELECT t.theme, t.month, count(*) FROM t JOIN top USING (theme) GROUP BY t.theme, t.month`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	byTheme := map[string]*ThemeCount{}
	var order []string
	for rows.Next() {
		var theme, month string
		var n int
		if err := rows.Scan(&theme, &month, &n); err != nil {
			return nil, err
		}
		tc, ok := byTheme[theme]
		if !ok {
			tc = &ThemeCount{Theme: theme, ByMonth: map[string]int{}}
			byTheme[theme] = tc
			order = append(order, theme)
		}
		tc.ByMonth[month] += n
		tc.Total += n
	}
	out := make([]ThemeCount, 0, len(order))
	for _, th := range order {
		out = append(out, *byTheme[th])
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Total != out[j].Total {
			return out[i].Total > out[j].Total
		}
		return out[i].Theme < out[j].Theme
	})
	return out, rows.Err()
}

// SetThemeAliases records which themes count as another (theme -> canonical),
// replacing any earlier alias for the same theme. Notes are left as written.
func (s *Store) SetThemeAliases(ctx context.Context, aliases map[string]string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	for theme, canonical := range aliases {
		theme, canonical = strings.ToLower(strings.TrimSpace(theme)), strings.TrimSpace(canonical)
		if theme == "" || canonical == "" || theme == strings.ToLower(canonical) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO theme_alias (theme, canonical) VALUES ($1, $2)
			ON CONFLICT (theme) DO UPDATE SET canonical = EXCLUDED.canonical`, theme, canonical); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type FeelingPoint struct {
	Date      time.Time `json:"date"`
	SessionID int64     `json:"session_id"`
	Name      string    `json:"name"`
	About     string    `json:"about"` // who or what it was about, or ""
	// PersonID is who About refers to, when it matches someone in people (see MatchPerson).
	PersonID  *int64 `json:"person_id"`
	Intensity int    `json:"intensity"`
	Rated     bool   `json:"rated"` // the user gave the number
}

func (s *Store) Feelings(ctx context.Context) ([]FeelingPoint, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.started_at, s.id, lower(f->>'name'), coalesce(f->>'about', ''), (f->>'intensity')::int, coalesce((f->>'rated')::boolean, false)
		FROM session_note n JOIN session s ON s.id = n.session_id, jsonb_array_elements(n.feelings) AS f
		ORDER BY s.started_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := []FeelingPoint{}
	for rows.Next() {
		var p FeelingPoint
		if err := rows.Scan(&p.Date, &p.SessionID, &p.Name, &p.About, &p.Intensity, &p.Rated); err != nil {
			return nil, err
		}
		p.Name = CanonicalFeeling(p.Name)
		out = append(out, p)
	}
	return out, rows.Err()
}

// RescoreStale recomputes old-format scores from saved answers. Running it
// again changes nothing, since rescored rows have the current shape.
func (s *Store) RescoreStale(ctx context.Context, score func(code string, answers map[int]int) (any, error)) (int, error) {
	stale, err := s.StaleScores(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for id, r := range stale {
		res, err := score(r.Code, r.Answers)
		if err != nil {
			return 0, fmt.Errorf("rescore response %d (%s): %w", id, r.Code, err)
		}
		if res == nil {
			continue
		}
		if err := s.SetScores(ctx, id, res); err != nil {
			return 0, err
		}
		n++
	}
	return n, nil
}

// MeasureChoices returns the questionnaires the user has switched on or off.
// A code that is missing has not been chosen and takes its default.
func (s *Store) MeasureChoices(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT code, active FROM measure_choice`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := map[string]bool{}
	for rows.Next() {
		var code string
		var active bool
		if err := rows.Scan(&code, &active); err != nil {
			return nil, err
		}
		out[code] = active
	}
	return out, rows.Err()
}

// SetMeasureActive switches a questionnaire on or off.
func (s *Store) SetMeasureActive(ctx context.Context, code string, active bool) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO measure_choice (code, active) VALUES ($1, $2)
		ON CONFLICT (code) DO UPDATE SET active = EXCLUDED.active, updated_at = now()`, code, active)
	return err
}
