package database

import (
	"context"
	"errors"
	"time"

	tbl "eddystone/.gen/eddystone/public/table"
	"eddystone/internal/library"

	"github.com/lib/pq"

	. "github.com/go-jet/jet/v2/postgres"
	"github.com/go-jet/jet/v2/qrm"
)

type Book struct {
	ID        int64     `alias:"book.id" json:"id"`
	Title     string    `alias:"book.title" json:"title"`
	Author    string    `alias:"book.author" json:"author"`
	Filename  string    `alias:"book.filename" json:"filename"`
	PageCount int32     `alias:"book.page_count" json:"page_count"`
	CreatedAt time.Time `alias:"book.created_at" json:"created_at"`
}

var bookCols = ColumnList{tbl.Book.ID, tbl.Book.Title, tbl.Book.Author, tbl.Book.Filename, tbl.Book.PageCount, tbl.Book.CreatedAt}

func (s *Store) CreateBook(ctx context.Context, title, author, filename string, pages int) (Book, error) {
	var out Book
	err := tbl.Book.INSERT(tbl.Book.Title, tbl.Book.Author, tbl.Book.Filename, tbl.Book.PageCount).
		VALUES(title, author, filename, pages).RETURNING(bookCols).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) Books(ctx context.Context) ([]Book, error) {
	out := []Book{}
	err := SELECT(bookCols).FROM(tbl.Book).ORDER_BY(tbl.Book.CreatedAt.DESC()).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) Book(ctx context.Context, id int64) (Book, error) {
	var out Book
	err := SELECT(bookCols).FROM(tbl.Book).WHERE(tbl.Book.ID.EQ(Int64(id))).QueryContext(ctx, s.db, &out)
	return out, notFound(err)
}

// DeleteBook removes a book and its drafting runs; drafts and skills made from it stay.
func (s *Store) DeleteBook(ctx context.Context, id int64) error {
	_, err := tbl.Book.DELETE().WHERE(tbl.Book.ID.EQ(Int64(id))).ExecContext(ctx, s.db)
	return err
}

type DraftJob struct {
	ID         int64          `alias:"skill_draft_job.id" json:"id"`
	BookID     int64          `alias:"skill_draft_job.book_id" json:"book_id"`
	FirstPage  int32          `alias:"skill_draft_job.first_page" json:"first_page"`
	LastPage   int32          `alias:"skill_draft_job.last_page" json:"last_page"`
	PageOffset int32          `alias:"skill_draft_job.page_offset" json:"page_offset"`
	Focus      string         `alias:"skill_draft_job.focus" json:"focus"`
	Status     DraftJobStatus `alias:"skill_draft_job.status" json:"status"`
	Error      *string        `alias:"skill_draft_job.error" json:"error"`
	// Batches of pages drafted so far, so a retry resumes after the last finished batch.
	BatchesDone  int32     `alias:"skill_draft_job.batches_done" json:"batches_done"`
	BatchesTotal int32     `alias:"skill_draft_job.batches_total" json:"batches_total"`
	CreatedAt    time.Time `alias:"skill_draft_job.created_at" json:"created_at"`
}

var jobCols = ColumnList{tbl.SkillDraftJob.ID, tbl.SkillDraftJob.BookID, tbl.SkillDraftJob.FirstPage, tbl.SkillDraftJob.LastPage,
	tbl.SkillDraftJob.PageOffset, tbl.SkillDraftJob.Focus, tbl.SkillDraftJob.Status, tbl.SkillDraftJob.Error, tbl.SkillDraftJob.BatchesDone, tbl.SkillDraftJob.BatchesTotal, tbl.SkillDraftJob.CreatedAt}

func (s *Store) CreateDraftJob(ctx context.Context, bookID int64, first, last, offset int, focus string) (DraftJob, error) {
	var out DraftJob
	err := tbl.SkillDraftJob.INSERT(tbl.SkillDraftJob.BookID, tbl.SkillDraftJob.FirstPage, tbl.SkillDraftJob.LastPage, tbl.SkillDraftJob.PageOffset, tbl.SkillDraftJob.Focus).
		VALUES(bookID, first, last, offset, focus).RETURNING(jobCols).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) DraftJob(ctx context.Context, id int64) (DraftJob, error) {
	var out DraftJob
	err := SELECT(jobCols).FROM(tbl.SkillDraftJob).WHERE(tbl.SkillDraftJob.ID.EQ(Int64(id))).QueryContext(ctx, s.db, &out)
	return out, notFound(err)
}

func (s *Store) DraftJobs(ctx context.Context) ([]DraftJob, error) {
	out := []DraftJob{}
	err := SELECT(jobCols).FROM(tbl.SkillDraftJob).ORDER_BY(tbl.SkillDraftJob.ID.DESC()).LIMIT(50).QueryContext(ctx, s.db, &out)
	return out, err
}

func (s *Store) PendingDraftJobIDs(ctx context.Context) ([]int64, error) {
	var rows []struct {
		ID int64 `alias:"skill_draft_job.id"`
	}
	err := SELECT(tbl.SkillDraftJob.ID).FROM(tbl.SkillDraftJob).WHERE(tbl.SkillDraftJob.Status.EQ(String("pending"))).
		ORDER_BY(tbl.SkillDraftJob.ID.ASC()).QueryContext(ctx, s.db, &rows)
	if errors.Is(err, qrm.ErrNoRows) {
		err = nil
	}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return ids, err
}

func (s *Store) SetDraftJobProgress(ctx context.Context, id int64, done, total int) error {
	_, err := tbl.SkillDraftJob.UPDATE(tbl.SkillDraftJob.BatchesDone, tbl.SkillDraftJob.BatchesTotal).SET(Int32(int32(done)), Int32(int32(total))).
		WHERE(tbl.SkillDraftJob.ID.EQ(Int64(id))).ExecContext(ctx, s.db)
	return err
}

func (s *Store) SetDraftJobStatus(ctx context.Context, id int64, status string, errMsg *string) error {
	_, err := tbl.SkillDraftJob.UPDATE(tbl.SkillDraftJob.Status, tbl.SkillDraftJob.Error).SET(String(status), stringOrNull(errMsg)).
		WHERE(tbl.SkillDraftJob.ID.EQ(Int64(id))).ExecContext(ctx, s.db)
	return err
}

type SkillRow struct {
	Slug       string         `alias:"skill.slug" json:"slug"`
	Markdown   string         `alias:"skill.markdown" json:"markdown"`
	Status     SkillStatus    `alias:"skill.status" json:"status"`
	JobID      *int64         `alias:"skill.job_id" json:"job_id"`
	MergedInto *string        `alias:"skill.merged_into" json:"merged_into"`
	Replaces   pq.StringArray `alias:"skill.replaces" json:"replaces"`
	UpdatedAt  time.Time      `alias:"skill.updated_at" json:"updated_at"`
}

var skillCols = ColumnList{tbl.Skill.Slug, tbl.Skill.Markdown, tbl.Skill.Status, tbl.Skill.JobID, tbl.Skill.MergedInto, tbl.Skill.Replaces, tbl.Skill.UpdatedAt}

// SkillSlugs lists every slug held in the skill table, drafts included.
func (s *Store) SkillSlugs(ctx context.Context) (map[string]bool, error) {
	rows, err := s.Skills(ctx, "")
	out := map[string]bool{}
	for _, r := range rows {
		out[r.Slug] = true
	}
	return out, err
}

// Skills lists skill rows with the given status, or all when status is empty.
func (s *Store) Skills(ctx context.Context, status string) ([]SkillRow, error) {
	cond := Bool(true)
	if status != "" {
		cond = tbl.Skill.Status.EQ(String(status))
	}
	out := []SkillRow{}
	err := SELECT(skillCols).FROM(tbl.Skill).WHERE(cond).ORDER_BY(tbl.Skill.CreatedAt.DESC()).QueryContext(ctx, s.db, &out)
	return out, err
}

// LibrarySource is the database side of the skill library: approved rows and retired slugs.
func (s *Store) LibrarySource(ctx context.Context) (library.Authored, error) {
	rows, err := s.Skills(ctx, "")
	out := library.Authored{Retired: map[string]string{}}
	for _, r := range rows {
		switch r.Status {
		case "approved":
			out.Markdown = append(out.Markdown, r.Markdown)
		case "retired":
			out.Retired[r.Slug] = deref(r.MergedInto)
		}
	}
	return out, err
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// PutSkill saves a skill row by slug, replacing whatever row the slug had: an edit
// (approved) or a removal (retired, keeping the text so old links can still say what it was).
func (s *Store) PutSkill(ctx context.Context, slug, markdown string, status SkillStatus, mergedInto *string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO skill (slug, markdown, status, merged_into) VALUES ($1, $2, $3, $4)
		ON CONFLICT (slug) DO UPDATE SET markdown = EXCLUDED.markdown, status = EXCLUDED.status,
			merged_into = EXCLUDED.merged_into, updated_at = now()`, slug, markdown, status, mergedInto)
	return err
}

// CreateMergeDraft saves Claude's combined skill as a draft that replaces the given slugs once approved.
func (s *Store) CreateMergeDraft(ctx context.Context, slug, markdown string, replaces []string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO skill (slug, markdown, replaces) VALUES ($1, $2, $3)`, slug, markdown, pq.StringArray(replaces))
	return err
}

// RetiredText is the last text of each skill being merged away, keyed by slug.
type RetiredText map[string]string

// ApproveMerge approves a merged draft in one transaction: the replaced skills are retired
// as merged into it, commitments that used any of replaces point at it, and every suggestion
// naming one of them is closed. replaced holds the text of those still in the library.
func (s *Store) ApproveMerge(ctx context.Context, slug string, replaces []string, replaced RetiredText) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if _, err := tx.ExecContext(ctx, `UPDATE skill SET status = 'approved', updated_at = now() WHERE slug = $1 AND status = 'draft'`, slug); err != nil {
		return err
	}
	for old, md := range replaced {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO skill (slug, markdown, status, merged_into) VALUES ($1, $2, 'retired', $3)
			ON CONFLICT (slug) DO UPDATE SET status = 'retired', merged_into = $3, updated_at = now()`, old, md, slug); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE commitment SET skill_slug = $1 WHERE skill_slug = ANY($2)`, slug, pq.StringArray(replaces)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE skill_merge_suggestion SET status = 'merged' WHERE status IN ('proposed', 'drafted') AND slugs && $1`, pq.StringArray(replaces)); err != nil {
		return err
	}
	return tx.Commit()
}

type MergeSuggestion struct {
	ID     int64          `json:"id"`
	Slugs  pq.StringArray `json:"slugs"`
	Reason string         `json:"reason"`
}

func (s *Store) MergeSuggestions(ctx context.Context) ([]MergeSuggestion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, slugs, reason FROM skill_merge_suggestion WHERE status = 'proposed' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck
	out := []MergeSuggestion{}
	for rows.Next() {
		var m MergeSuggestion
		if err := rows.Scan(&m.ID, &m.Slugs, &m.Reason); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// PairOf is a and b in sorted order, a key for a pair of skills.
func PairOf(a, b string) [2]string {
	if a > b {
		a, b = b, a
	}
	return [2]string{a, b}
}

func pairsOf(slugs []string) [][2]string {
	var out [][2]string
	for i := range slugs {
		for _, b := range slugs[i+1:] {
			out = append(out, PairOf(slugs[i], b))
		}
	}
	return out
}

// ReviewedPairs is every pair of skills that have shared a merge suggestion: dismissed
// ones were judged not to be duplicates; the rest are open, drafted or already merged.
func (s *Store) ReviewedPairs(ctx context.Context) (dismissed, other map[[2]string]bool, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT slugs, status FROM skill_merge_suggestion`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close() //nolint:errcheck
	dismissed, other = map[[2]string]bool{}, map[[2]string]bool{}
	for rows.Next() {
		var slugs pq.StringArray
		var status string
		if err := rows.Scan(&slugs, &status); err != nil {
			return nil, nil, err
		}
		for _, p := range pairsOf(slugs) {
			if status == "dismissed" {
				dismissed[p] = true
			} else {
				other[p] = true
			}
		}
	}
	return dismissed, other, rows.Err()
}

// AddMergeSuggestions adds new overlap groups to the open list. Open ones stay, and a group
// is skipped unless it has a pair of skills no earlier suggestion grouped, so a dismissed
// pair doesn't come back inside a different group and the list settles instead of churning.
func (s *Store) AddMergeSuggestions(ctx context.Context, groups []MergeSuggestion) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	dismissed, other, err := s.ReviewedPairs(ctx)
	if err != nil {
		return err
	}
	for _, g := range groups {
		fresh := false
		for _, p := range pairsOf(g.Slugs) {
			if !dismissed[p] && !other[p] {
				fresh = true
			}
		}
		if !fresh {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO skill_merge_suggestion (slugs, reason) VALUES ($1, $2)`, g.Slugs, g.Reason); err != nil {
			return err
		}
		for _, p := range pairsOf(g.Slugs) {
			other[p] = true
		}
	}
	return tx.Commit()
}

// MarkMergeDrafted takes the suggestion for exactly these slugs off the open list while
// its combined draft waits for review.
func (s *Store) MarkMergeDrafted(ctx context.Context, slugs []string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE skill_merge_suggestion SET status = 'drafted'
		WHERE status = 'proposed' AND slugs @> $1 AND slugs <@ $1`, pq.StringArray(slugs))
	return err
}

// ReopenMergeSuggestion puts a drafted suggestion back on the open list when its draft is discarded.
func (s *Store) ReopenMergeSuggestion(ctx context.Context, slugs []string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE skill_merge_suggestion SET status = 'proposed'
		WHERE status = 'drafted' AND slugs @> $1 AND slugs <@ $1`, pq.StringArray(slugs))
	return err
}

func (s *Store) SetMergeSuggestionStatus(ctx context.Context, id int64, status string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE skill_merge_suggestion SET status = $2 WHERE id = $1`, id, status)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) Skill(ctx context.Context, slug string) (SkillRow, error) {
	var out SkillRow
	err := SELECT(skillCols).FROM(tbl.Skill).WHERE(tbl.Skill.Slug.EQ(String(slug))).QueryContext(ctx, s.db, &out)
	return out, notFound(err)
}

func (s *Store) CreateSkillDraft(ctx context.Context, slug, markdown string, jobID int64) error {
	_, err := tbl.Skill.INSERT(tbl.Skill.Slug, tbl.Skill.Markdown, tbl.Skill.JobID).VALUES(slug, markdown, jobID).ExecContext(ctx, s.db)
	return err
}

// UpdateSkill changes a skill's text and status. A renamed slug moves the row.
func (s *Store) UpdateSkill(ctx context.Context, slug, newSlug, markdown, status string) error {
	res, err := tbl.Skill.UPDATE(tbl.Skill.Slug, tbl.Skill.Markdown, tbl.Skill.Status, tbl.Skill.UpdatedAt).
		SET(String(newSlug), String(markdown), String(status), NOW()).
		WHERE(tbl.Skill.Slug.EQ(String(slug))).ExecContext(ctx, s.db)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteSkill(ctx context.Context, slug string) error {
	_, err := tbl.Skill.DELETE().WHERE(tbl.Skill.Slug.EQ(String(slug))).ExecContext(ctx, s.db)
	return err
}
